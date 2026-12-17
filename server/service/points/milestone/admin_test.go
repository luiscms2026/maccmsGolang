package milestone

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
)

// adminMemoryStore is a synthetic in-memory store implementing both the admin
// AdminStore interface and the claim Store interface (milestone.go), so the
// "disable → Claim returns sign_milestone_not_found" composition can be
// exercised against one shared row set. It is not shared across processes and
// must not persist real data.
type adminMemoryStore struct {
	mu         sync.Mutex
	nextID     int64
	milestones map[int64]*AdminMilestone
	claims     map[[2]int64]*ClaimRecord

	// Fault injection (test-only). When non-nil, the matching method returns
	// this error instead of doing its work.
	listErr      error
	findErr      error
	createErr    error
	saveErr      error
	deleteErr    error
	milestoneErr error
	claimedErr   error
	recordErr    error
}

func newAdminMemoryStore() *adminMemoryStore {
	return &adminMemoryStore{
		nextID:     1,
		milestones: map[int64]*AdminMilestone{},
		claims:     map[[2]int64]*ClaimRecord{},
	}
}

// ——— AdminStore ———

func (s *adminMemoryStore) List(_ context.Context) ([]AdminMilestone, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]AdminMilestone, 0, len(s.milestones))
	for _, m := range s.milestones {
		out = append(out, *m)
	}
	return out, nil
}

func (s *adminMemoryStore) Find(_ context.Context, id int64) (*AdminMilestone, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.findErr != nil {
		return nil, false, s.findErr
	}
	m, ok := s.milestones[id]
	if !ok {
		return nil, false, nil
	}
	cp := *m
	return &cp, true, nil
}

func (s *adminMemoryStore) Create(_ context.Context, m AdminMilestone) (*AdminMilestone, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createErr != nil {
		return nil, s.createErr
	}
	m.ID = s.nextID
	s.nextID++
	s.milestones[m.ID] = &m
	cp := m
	return &cp, nil
}

func (s *adminMemoryStore) Save(_ context.Context, id int64, m AdminMilestone) (*AdminMilestone, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return nil, s.saveErr
	}
	if _, ok := s.milestones[id]; !ok {
		return nil, ErrAdminNotFound
	}
	m.ID = id
	s.milestones[id] = &m
	cp := m
	return &cp, nil
}

// Delete implements the atomic AdminStore.Delete contract: the existence
// check, the sign_milestone_log reference check and the delete happen under one
// lock (the in-memory analogue of a single transaction), so not_found takes
// priority over in_use and no partial state is observable.
func (s *adminMemoryStore) Delete(_ context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	if _, ok := s.milestones[id]; !ok {
		return ErrAdminNotFound
	}
	for k := range s.claims {
		if k[1] == id {
			return ErrMilestoneInUse
		}
	}
	delete(s.milestones, id)
	return nil
}

// ——— claim Store (milestone.go) ———

func (s *adminMemoryStore) Milestone(_ context.Context, id int64) (*Milestone, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.milestoneErr != nil {
		return nil, false, s.milestoneErr
	}
	m, ok := s.milestones[id]
	if !ok {
		return nil, false, nil
	}
	return &Milestone{ID: m.ID, Name: m.Name, Days: m.Days, Points: m.Points, Status: m.Status}, true, nil
}

func (s *adminMemoryStore) Claimed(_ context.Context, userID, milestoneID int64) (*ClaimRecord, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimedErr != nil {
		return nil, false, s.claimedErr
	}
	r, ok := s.claims[[2]int64{userID, milestoneID}]
	if !ok {
		return nil, false, nil
	}
	cp := *r
	return &cp, true, nil
}

func (s *adminMemoryStore) RecordClaim(_ context.Context, userID int64, m *Milestone) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recordErr != nil {
		return 0, s.recordErr
	}
	key := [2]int64{userID, m.ID}
	if _, exists := s.claims[key]; exists {
		return 0, ErrAlreadyClaimed
	}
	s.claims[key] = &ClaimRecord{Days: m.Days, Points: m.Points}
	balance := int64(0)
	for _, r := range s.claims {
		balance += r.Points
	}
	return balance, nil
}

// ——— test helpers ———

func strp(s string) *string { return &s }
func intp(i int) *int       { return &i }
func i64p(i int64) *int64   { return &i }

// seedMilestone inserts a full milestone row directly into the store, bypassing
// the service validation, for tests that need a pre-existing row (e.g. a claim
// reference).
func (s *adminMemoryStore) seedMilestone(m AdminMilestone) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.ID == 0 {
		m.ID = s.nextID
		s.nextID++
	}
	s.milestones[m.ID] = &m
}

// seedClaim inserts a claim-log row directly, for the reference-protection
// tests.
func (s *adminMemoryStore) seedClaim(userID, milestoneID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claims[[2]int64{userID, milestoneID}] = &ClaimRecord{Points: 100}
}

// ——— create / validation ———

func TestAdminCreateDefaults(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	svc := NewAdminService(st)

	m, err := svc.Create(ctx, WriteInput{
		Name:   strp("连签 7 天"),
		Days:   intp(7),
		Points: i64p(100),
	})
	if err != nil {
		t.Fatalf("Create() error = %v, want nil", err)
	}
	if m.ID == 0 {
		t.Fatalf("Create() ID = 0, want assigned")
	}
	if m.Name != "连签 7 天" || m.Days != 7 || m.Points != 100 {
		t.Fatalf("Create() = %+v, want name/days/points preserved", m)
	}
	if m.Icon != "" || m.Description != "" || m.Sort != 0 || m.Status != StatusEnabled {
		t.Fatalf("Create() defaults = icon %q desc %q sort %d status %d, want \"\"/\"\"/0/1",
			m.Icon, m.Description, m.Sort, m.Status)
	}
	if m.CreatedAt == "" || m.UpdatedAt == "" {
		t.Fatalf("Create() timestamps empty: created %q updated %q", m.CreatedAt, m.UpdatedAt)
	}
}

func TestAdminCreateExplicitDisabled(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	svc := NewAdminService(st)

	m, err := svc.Create(ctx, WriteInput{
		Name:   strp("连签 3 天"),
		Days:   intp(3),
		Points: i64p(30),
		Status: intp(StatusDisabled),
		Icon:   strp("icon.png"),
		Sort:   intp(5),
	})
	if err != nil {
		t.Fatalf("Create() error = %v, want nil", err)
	}
	if m.Status != StatusDisabled || m.Icon != "icon.png" || m.Sort != 5 {
		t.Fatalf("Create() = %+v, want status 0 / icon icon.png / sort 5", m)
	}
}

func TestAdminCreateValidation(t *testing.T) {
	cases := []struct {
		name string
		in   WriteInput
	}{
		{"missing name", WriteInput{Days: intp(7), Points: i64p(100)}},
		{"empty name", WriteInput{Name: strp(""), Days: intp(7), Points: i64p(100)}},
		{"name too long", WriteInput{Name: strp(strings.Repeat("名", 101)), Days: intp(7), Points: i64p(100)}},
		{"missing days", WriteInput{Name: strp("x"), Points: i64p(100)}},
		{"days zero", WriteInput{Name: strp("x"), Days: intp(0), Points: i64p(100)}},
		{"days negative", WriteInput{Name: strp("x"), Days: intp(-1), Points: i64p(100)}},
		{"missing points", WriteInput{Name: strp("x"), Days: intp(7)}},
		{"points negative", WriteInput{Name: strp("x"), Days: intp(7), Points: i64p(-1)}},
		{"icon too long", WriteInput{Name: strp("x"), Days: intp(7), Points: i64p(100), Icon: strp(strings.Repeat("i", 256))}},
		{"description too long", WriteInput{Name: strp("x"), Days: intp(7), Points: i64p(100), Description: strp(strings.Repeat("d", 256))}},
		{"status out of range", WriteInput{Name: strp("x"), Days: intp(7), Points: i64p(100), Status: intp(2)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := newAdminMemoryStore()
			svc := NewAdminService(st)
			_, err := svc.Create(context.Background(), c.in)
			if AdminCode(err) != CodeAdminValidation {
				t.Fatalf("Create(%+v) error = %v, want validation_failed", c.in, err)
			}
			if len(st.milestones) != 0 {
				t.Fatalf("Create(%+v) wrote %d rows, want 0", c.in, len(st.milestones))
			}
		})
	}
}

// ——— detail ———

func TestAdminDetail(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	st.seedMilestone(AdminMilestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled})

	svc := NewAdminService(st)
	m, err := svc.Detail(ctx, 7)
	if err != nil {
		t.Fatalf("Detail(7) error = %v, want nil", err)
	}
	if m.ID != 7 || m.Name != "连签 7 天" || m.Days != 7 || m.Points != 100 {
		t.Fatalf("Detail(7) = %+v, want id 7 / 连签 7 天 / 7 / 100", m)
	}
}

func TestAdminDetailNotFound(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	svc := NewAdminService(st)

	_, err := svc.Detail(ctx, 99)
	if AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Detail(99) error = %v, want not_found", err)
	}
}

// ——— update ———

func TestAdminUpdatePartialPreservesUnsubmitted(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	st.seedMilestone(AdminMilestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Icon: "keep.png", Description: "desc", Sort: 3, Status: StatusEnabled})
	svc := NewAdminService(st)

	m, err := svc.Update(ctx, 7, WriteInput{Days: intp(9)})
	if err != nil {
		t.Fatalf("Update() error = %v, want nil", err)
	}
	if m.Days != 9 {
		t.Fatalf("Update() days = %d, want 9", m.Days)
	}
	// Unsubmitted fields must keep their original values (v11 partial update).
	if m.Name != "连签 7 天" || m.Points != 100 || m.Icon != "keep.png" || m.Description != "desc" || m.Sort != 3 || m.Status != StatusEnabled {
		t.Fatalf("Update() clobbered unsubmitted fields: %+v", m)
	}
	if m.UpdatedAt == "" {
		t.Fatalf("Update() updated_at empty")
	}
}

func TestAdminUpdateValidation(t *testing.T) {
	cases := []struct {
		name string
		in   WriteInput
	}{
		{"days zero", WriteInput{Days: intp(0)}},
		{"points negative", WriteInput{Points: i64p(-1)}},
		{"name too long", WriteInput{Name: strp(strings.Repeat("名", 101))}},
		{"status out of range", WriteInput{Status: intp(2)}},
		{"icon too long", WriteInput{Icon: strp(strings.Repeat("i", 256))}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := newAdminMemoryStore()
			st.seedMilestone(AdminMilestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled})
			svc := NewAdminService(st)
			_, err := svc.Update(context.Background(), 7, c.in)
			if AdminCode(err) != CodeAdminValidation {
				t.Fatalf("Update(%+v) error = %v, want validation_failed", c.in, err)
			}
		})
	}
}

// TestAdminUpdateEmptyInputRejected pins the v11 controller's `$data === []`
// gate: an update that submits no field is validation_failed, and must not
// refresh updated_at or touch the row.
func TestAdminUpdateEmptyInputRejected(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	st.seedMilestone(AdminMilestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled})
	svc := NewAdminService(st)

	_, err := svc.Update(ctx, 7, WriteInput{})
	if AdminCode(err) != CodeAdminValidation {
		t.Fatalf("Update(empty) error = %v, want validation_failed", err)
	}
	if m, _, _ := st.Find(ctx, 7); m == nil || m.Name != "连签 7 天" {
		t.Fatalf("Update(empty) touched the row: %+v", m)
	}
}

// TestAdminUpdateValidationPrecedesExistence pins the v11 controller order:
// the field validation runs before the service's existence check, so an
// unknown id together with an invalid field returns validation_failed (422),
// not not_found (404).
func TestAdminUpdateValidationPrecedesExistence(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	svc := NewAdminService(st)

	_, err := svc.Update(ctx, 999, WriteInput{Days: intp(0)})
	if AdminCode(err) != CodeAdminValidation {
		t.Fatalf("Update(unknown id, days=0) error = %v, want validation_failed", err)
	}
}

func TestAdminUpdateNotFound(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	svc := NewAdminService(st)

	_, err := svc.Update(ctx, 99, WriteInput{Days: intp(9)})
	if AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Update(99) error = %v, want not_found", err)
	}
}

// ——— list ———

func TestAdminListOrderingAndTotal(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	// Insert out of order: sort 2/days 3, sort 1/days 30, sort 1/days 7,
	// sort 2/days 1. Expected order: sort 1 (days 7 then 30), sort 2 (days 1 then 3).
	st.seedMilestone(AdminMilestone{ID: 1, Name: "a", Days: 3, Points: 1, Sort: 2, Status: StatusEnabled})
	st.seedMilestone(AdminMilestone{ID: 2, Name: "b", Days: 30, Points: 1, Sort: 1, Status: StatusEnabled})
	st.seedMilestone(AdminMilestone{ID: 3, Name: "c", Days: 7, Points: 1, Sort: 1, Status: StatusEnabled})
	st.seedMilestone(AdminMilestone{ID: 4, Name: "d", Days: 1, Points: 1, Sort: 2, Status: StatusEnabled})

	svc := NewAdminService(st)
	items, total, err := svc.List(ctx, nil, 1, 20)
	if err != nil {
		t.Fatalf("List() error = %v, want nil", err)
	}
	if total != 4 {
		t.Fatalf("List() total = %d, want 4", total)
	}
	want := []int64{3, 2, 4, 1} // sort asc, days asc
	if len(items) != 4 {
		t.Fatalf("List() len = %d, want 4", len(items))
	}
	for i, id := range want {
		if items[i].ID != id {
			t.Fatalf("List()[%d].ID = %d, want %d (order %v)", i, items[i].ID, id, want)
		}
	}
}

func TestAdminListStatusFilterAndPagination(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	st.seedMilestone(AdminMilestone{ID: 1, Name: "a", Days: 1, Points: 1, Sort: 0, Status: StatusEnabled})
	st.seedMilestone(AdminMilestone{ID: 2, Name: "b", Days: 2, Points: 1, Sort: 0, Status: StatusDisabled})
	st.seedMilestone(AdminMilestone{ID: 3, Name: "c", Days: 3, Points: 1, Sort: 0, Status: StatusEnabled})

	svc := NewAdminService(st)

	enabled := intp(StatusEnabled)
	items, total, err := svc.List(ctx, enabled, 1, 20)
	if err != nil {
		t.Fatalf("List(status=1) error = %v, want nil", err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("List(status=1) = total %d len %d, want 2/2", total, len(items))
	}

	disabled := intp(StatusDisabled)
	items, total, err = svc.List(ctx, disabled, 1, 20)
	if err != nil {
		t.Fatalf("List(status=0) error = %v, want nil", err)
	}
	if total != 1 || len(items) != 1 || items[0].ID != 2 {
		t.Fatalf("List(status=0) = total %d items %+v, want 1 / [id 2]", total, items)
	}

	// Pagination: page 1 per_page 1 over 4 rows (no filter).
	st.seedMilestone(AdminMilestone{ID: 4, Name: "d", Days: 4, Points: 1, Sort: 0, Status: StatusEnabled})
	page, total, err := svc.List(ctx, nil, 1, 1)
	if err != nil {
		t.Fatalf("List(page=1) error = %v", err)
	}
	if total != 4 || len(page) != 1 {
		t.Fatalf("List(page=1,per_page=1) = total %d len %d, want 4/1", total, len(page))
	}
	outOfRange, _, err := svc.List(ctx, nil, 99, 1)
	if err != nil {
		t.Fatalf("List(page=99) error = %v", err)
	}
	if len(outOfRange) != 0 {
		t.Fatalf("List(page=99) len = %d, want 0", len(outOfRange))
	}
}

// TestAdminListStatusOutOfRange pins that the service rejects a status outside
// {0,1}, mirroring the v11 controller's `?status=` ∈ ['0','1'] gate.
func TestAdminListStatusOutOfRange(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	st.seedMilestone(AdminMilestone{ID: 1, Name: "a", Days: 1, Points: 1, Status: StatusEnabled})
	svc := NewAdminService(st)

	for _, bad := range []int{-1, 2, 100} {
		_, _, err := svc.List(ctx, intp(bad), 1, 20)
		if AdminCode(err) != CodeAdminValidation {
			t.Fatalf("List(status=%d) error = %v, want validation_failed", bad, err)
		}
	}
}

// TestAdminListPageOverflowDoesNotPanic pins the overflow guard in
// paginateAdmin: a hostile (page, perPage) whose (page-1)*perPage would
// overflow int must return an empty slice instead of panicking.
func TestAdminListPageOverflowDoesNotPanic(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	st.seedMilestone(AdminMilestone{ID: 1, Name: "a", Days: 1, Points: 1, Sort: 0, Status: StatusEnabled})
	svc := NewAdminService(st)

	items, _, err := svc.List(ctx, nil, maxInt, maxInt)
	if err != nil {
		t.Fatalf("List(overflow) error = %v, want nil", err)
	}
	if len(items) != 0 {
		t.Fatalf("List(overflow) len = %d, want 0", len(items))
	}
}

// ——— delete / reference protection ———

func TestAdminDeleteUnreferenced(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	st.seedMilestone(AdminMilestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled})

	svc := NewAdminService(st)
	if err := svc.Delete(ctx, 7); err != nil {
		t.Fatalf("Delete(7) error = %v, want nil", err)
	}
	if _, found, _ := st.Find(ctx, 7); found {
		t.Fatalf("Delete(7) left the row behind")
	}
}

func TestAdminDeleteReferencedRejected(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	st.seedMilestone(AdminMilestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled})
	st.seedClaim(1, 7)

	svc := NewAdminService(st)
	err := svc.Delete(ctx, 7)
	if AdminCode(err) != CodeSignMilestoneInUse {
		t.Fatalf("Delete(7) error = %v, want sign_milestone_in_use", err)
	}
	if _, found, _ := st.Find(ctx, 7); !found {
		t.Fatalf("Delete(7) removed a referenced milestone")
	}
}

func TestAdminDeleteNotFound(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	svc := NewAdminService(st)

	err := svc.Delete(ctx, 99)
	if AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Delete(99) error = %v, want not_found", err)
	}
}

func TestAdminDeleteNotFoundPrecedesInUse(t *testing.T) {
	// A missing id surfaces not_found, never in_use, even if some other row is
	// referenced (the existence check runs first).
	ctx := context.Background()
	st := newAdminMemoryStore()
	st.seedMilestone(AdminMilestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled})
	st.seedClaim(1, 7)

	svc := NewAdminService(st)
	err := svc.Delete(ctx, 99)
	if AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Delete(99) error = %v, want not_found", err)
	}
}

// ——— store error propagation ———

func TestAdminStoreErrorsPropagate(t *testing.T) {
	ctx := context.Background()
	sentinel := errors.New("db down")

	t.Run("list", func(t *testing.T) {
		st := newAdminMemoryStore()
		st.listErr = sentinel
		_, _, err := NewAdminService(st).List(ctx, nil, 1, 20)
		if !errors.Is(err, sentinel) {
			t.Fatalf("List() error = %v, want sentinel", err)
		}
	})
	t.Run("detail", func(t *testing.T) {
		st := newAdminMemoryStore()
		st.findErr = sentinel
		_, err := NewAdminService(st).Detail(ctx, 1)
		if !errors.Is(err, sentinel) {
			t.Fatalf("Detail() error = %v, want sentinel", err)
		}
	})
	t.Run("delete", func(t *testing.T) {
		st := newAdminMemoryStore()
		st.seedMilestone(AdminMilestone{ID: 7, Days: 7})
		st.deleteErr = sentinel
		err := NewAdminService(st).Delete(ctx, 7)
		if !errors.Is(err, sentinel) {
			t.Fatalf("Delete() error = %v, want sentinel", err)
		}
	})
	t.Run("create", func(t *testing.T) {
		st := newAdminMemoryStore()
		st.createErr = sentinel
		_, err := NewAdminService(st).Create(ctx, WriteInput{Name: strp("x"), Days: intp(7), Points: i64p(100)})
		if !errors.Is(err, sentinel) {
			t.Fatalf("Create() error = %v, want sentinel", err)
		}
	})
}

// ——— composition: disable → Claim returns sign_milestone_not_found ———

// TestAdminDisableThenClaimNotFound is the task's positive acceptance: after an
// admin disables a milestone (status=0), a member's Claim returns
// sign_milestone_not_found, exactly as if the milestone did not exist.
func TestAdminDisableThenClaimNotFound(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	admin := NewAdminService(st)
	claim := NewService(st)

	m, err := admin.Create(ctx, WriteInput{
		Name:   strp("连签 7 天"),
		Days:   intp(7),
		Points: i64p(100),
		Status: intp(StatusEnabled),
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// Enabled: a member with a 7-day streak can claim.
	if _, err := claim.Claim(ctx, 1, m.ID, 7); err != nil {
		t.Fatalf("Claim(enabled) error = %v, want nil", err)
	}

	// Disable via admin Update.
	if _, err := admin.Update(ctx, m.ID, WriteInput{Status: intp(StatusDisabled)}); err != nil {
		t.Fatalf("Update(status=0) error = %v", err)
	}

	// Now the same claim (with a sufficient streak) is not_found.
	_, err = claim.Claim(ctx, 2, m.ID, 7)
	if NotFoundCode(err) != CodeNotFound {
		t.Fatalf("Claim(disabled) error = %v, want sign_milestone_not_found", err)
	}
}

// TestAdminCreateDisabledThenClaimNotFound pins that a milestone created
// already-disabled is likewise unclaimable.
func TestAdminCreateDisabledThenClaimNotFound(t *testing.T) {
	ctx := context.Background()
	st := newAdminMemoryStore()
	admin := NewAdminService(st)
	claim := NewService(st)

	m, err := admin.Create(ctx, WriteInput{
		Name:   strp("连签 3 天"),
		Days:   intp(3),
		Points: i64p(30),
		Status: intp(StatusDisabled),
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	_, err = claim.Claim(ctx, 1, m.ID, 3)
	if NotFoundCode(err) != CodeNotFound {
		t.Fatalf("Claim(disabled-at-create) error = %v, want sign_milestone_not_found", err)
	}
}

// ——— permission points ———

func TestAdminPermissionConstants(t *testing.T) {
	if PermSignRead != "sign.read" || PermSignCreate != "sign.create" ||
		PermSignUpdate != "sign.update" || PermSignDelete != "sign.delete" {
		t.Fatalf("permission points = %q %q %q %q, want sign.read/create/update/delete",
			PermSignRead, PermSignCreate, PermSignUpdate, PermSignDelete)
	}
}

// TestPermissionPointsCatalogShape pins that PermissionPoints() returns the
// exact name→(path, method) mapping from routes.tsv V36525/V36569/V36605/
// V36638/V36679, so the integrator's DefaultCatalog() append is a drop-in.
func TestPermissionPointsCatalogShape(t *testing.T) {
	points := PermissionPoints()
	byName := map[string]permissions.Point{}
	for _, p := range points {
		if _, dup := byName[p.Name]; dup {
			t.Fatalf("duplicate point %q", p.Name)
		}
		byName[p.Name] = p
	}

	want := map[string][]permissions.Action{
		PermSignRead: {
			{Path: "/admin/sign/milestones", Method: "GET"},
			{Path: "/admin/sign/milestones/:id", Method: "GET"},
		},
		PermSignCreate: {
			{Path: "/admin/sign/milestones", Method: "POST"},
		},
		PermSignUpdate: {
			{Path: "/admin/sign/milestones/:id", Method: "PUT"},
		},
		PermSignDelete: {
			{Path: "/admin/sign/milestones/:id", Method: "DELETE"},
		},
	}
	for name, actions := range want {
		p, ok := byName[name]
		if !ok {
			t.Fatalf("PermissionPoints() missing %q", name)
		}
		if p.Group != "sign" {
			t.Fatalf("point %q group = %q, want sign", name, p.Group)
		}
		if len(p.Actions) != len(actions) {
			t.Fatalf("point %q actions = %v, want %v", name, p.Actions, actions)
		}
		for i, a := range actions {
			if p.Actions[i] != a {
				t.Fatalf("point %q action[%d] = %+v, want %+v", name, i, p.Actions[i], a)
			}
		}
	}
	if len(points) != len(want) {
		t.Fatalf("PermissionPoints() returned %d points, want %d", len(points), len(want))
	}
}

// TestPermissionPointsAuthorizeAdminRoutes drives the real D01 permissions.Set
// authorization judgment (which mirrors GVA Casbin keyMatch2) over the
// exported points: a role holding sign.read authorizes the two GET endpoints
// but not the create/update/delete endpoints, and each write point authorizes
// exactly its own endpoint.
func TestPermissionPointsAuthorizeAdminRoutes(t *testing.T) {
	setFor := func(names ...string) *permissions.Set {
		s := permissions.NewSet()
		for _, p := range PermissionPoints() {
			for _, want := range names {
				if p.Name == want {
					for _, a := range p.Actions {
						s.Add(a)
					}
				}
			}
		}
		return s
	}

	read := setFor(PermSignRead)
	if !read.AllowsRequest("/admin/sign/milestones", "GET") {
		t.Fatal("sign.read must authorize GET /admin/sign/milestones")
	}
	if !read.AllowsRequest("/admin/sign/milestones/1", "GET") {
		t.Fatal("sign.read must authorize GET /admin/sign/milestones/:id")
	}
	if read.AllowsRequest("/admin/sign/milestones", "POST") {
		t.Fatal("sign.read must NOT authorize POST create")
	}
	if read.AllowsRequest("/admin/sign/milestones/1", "PUT") {
		t.Fatal("sign.read must NOT authorize PUT update")
	}
	if read.AllowsRequest("/admin/sign/milestones/1", "DELETE") {
		t.Fatal("sign.read must NOT authorize DELETE")
	}

	create := setFor(PermSignCreate)
	if !create.AllowsRequest("/admin/sign/milestones", "POST") {
		t.Fatal("sign.create must authorize POST /admin/sign/milestones")
	}
	if create.AllowsRequest("/admin/sign/milestones", "GET") {
		t.Fatal("sign.create must NOT authorize GET list")
	}

	update := setFor(PermSignUpdate)
	if !update.AllowsRequest("/admin/sign/milestones/1", "PUT") {
		t.Fatal("sign.update must authorize PUT /admin/sign/milestones/:id")
	}
	if update.AllowsRequest("/admin/sign/milestones/1", "DELETE") {
		t.Fatal("sign.update must NOT authorize DELETE")
	}

	del := setFor(PermSignDelete)
	if !del.AllowsRequest("/admin/sign/milestones/1", "DELETE") {
		t.Fatal("sign.delete must authorize DELETE /admin/sign/milestones/:id")
	}
	if del.AllowsRequest("/admin/sign/milestones/1", "PUT") {
		t.Fatal("sign.delete must NOT authorize PUT")
	}
}

// TestAdminNoPermissionRejected is the task's "无权限拒绝" negative acceptance
// at the component level: a role holding no sign.* point authorizes none of the
// five admin endpoints (the real permissions.Set.AllowsRequest judgment, which
// the HTTP/Casbin adapter uses to emit 403). The HTTP 401/403 mapping and the
// Casbin binding remain the integrator's wiring-phase job.
func TestAdminNoPermissionRejected(t *testing.T) {
	empty := permissions.NewSet()
	all := []struct{ path, method string }{
		{"/admin/sign/milestones", "GET"},
		{"/admin/sign/milestones", "POST"},
		{"/admin/sign/milestones/1", "GET"},
		{"/admin/sign/milestones/1", "PUT"},
		{"/admin/sign/milestones/1", "DELETE"},
	}
	for _, r := range all {
		if empty.AllowsRequest(r.path, r.method) {
			t.Fatalf("empty permission set authorized %s %s, want deny", r.method, r.path)
		}
	}

	// A non-empty set holding an unrelated point (e.g. admin.read) must not
	// authorize the sign endpoints either.
	unrelated := permissions.NewSet(permissions.Action{Path: "/admin/admins", Method: "GET"})
	if unrelated.AllowsRequest("/admin/sign/milestones", "GET") {
		t.Fatal("unrelated admin.read set authorized GET /admin/sign/milestones, want deny")
	}
}

// TestD18 is the D18 domain entry for the sign-milestone admin CRUD slice. It
// aggregates the component-level acceptance assertions behind routes.tsv
// V36525 (list), V36569 (create), V36605 (detail), V36638 (update) and V36679
// (delete), plus the task's positive acceptance (disable → Claim returns
// sign_milestone_not_found) and negative acceptances (referenced delete
// rejected; no-permission denied), so `go test -run '^TestD18$'` never passes
// with zero tests. It is deliberately the service-layer slice: the HTTP
// handler/route wiring, the Casbin registration and the real 401/403/404/422
// mapping for those five endpoints remain the integrator's wiring-phase job and
// are not simulated here.
func TestD18(t *testing.T) {
	t.Run("V36525_List", func(t *testing.T) {
		t.Run("OrderingAndTotal", TestAdminListOrderingAndTotal)
		t.Run("StatusFilterAndPagination", TestAdminListStatusFilterAndPagination)
		t.Run("StatusOutOfRange", TestAdminListStatusOutOfRange)
	})
	t.Run("V36569_Create", func(t *testing.T) {
		t.Run("Defaults", TestAdminCreateDefaults)
		t.Run("ExplicitDisabled", TestAdminCreateExplicitDisabled)
		t.Run("Validation", TestAdminCreateValidation)
	})
	t.Run("V36605_Detail", func(t *testing.T) {
		t.Run("Found", TestAdminDetail)
		t.Run("NotFound", TestAdminDetailNotFound)
	})
	t.Run("V36638_Update", func(t *testing.T) {
		t.Run("PartialPreservesUnsubmitted", TestAdminUpdatePartialPreservesUnsubmitted)
		t.Run("Validation", TestAdminUpdateValidation)
		t.Run("EmptyInputRejected", TestAdminUpdateEmptyInputRejected)
		t.Run("NotFound", TestAdminUpdateNotFound)
	})
	t.Run("V36679_Delete", func(t *testing.T) {
		t.Run("Unreferenced", TestAdminDeleteUnreferenced)
		t.Run("ReferencedRejected", TestAdminDeleteReferencedRejected)
		t.Run("NotFound", TestAdminDeleteNotFound)
	})
	t.Run("Positive_DisableThenClaimNotFound", TestAdminDisableThenClaimNotFound)
	t.Run("Negative_DeleteProtection", TestAdminDeleteReferencedRejected)
	t.Run("Negative_NoPermissionRejected", TestAdminNoPermissionRejected)
}
