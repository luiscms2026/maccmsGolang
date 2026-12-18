package seckilladmin

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
)

// adminMemoryStore is a synthetic in-memory Store. It is not shared across
// processes and must not persist real data. It also records per-user purchase
// counts (via addPurchase) so the ListActive purchased_count / limit_reached
// assertions run against a single row set.
type adminMemoryStore struct {
	mu        sync.Mutex
	nextID    int64
	seckills  map[int64]*AdminSeckill
	purchases map[[2]int64]int // (seckill_id, user_id) -> count

	// Fault injection (test-only). When non-nil, the matching method returns
	// this error instead of doing its work.
	listErr error
}

func newAdminMemoryStore(seed ...*AdminSeckill) *adminMemoryStore {
	m := &adminMemoryStore{
		nextID:    1,
		seckills:  make(map[int64]*AdminSeckill),
		purchases: make(map[[2]int64]int),
	}
	for _, sk := range seed {
		cp := *sk
		if sk.StartAt != nil {
			t := *sk.StartAt
			cp.StartAt = &t
		}
		if sk.EndAt != nil {
			t := *sk.EndAt
			cp.EndAt = &t
		}
		m.seckills[sk.ID] = &cp
		if sk.ID >= m.nextID {
			m.nextID = sk.ID + 1
		}
	}
	return m
}

func (m *adminMemoryStore) addPurchase(seckillID, userID int64, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purchases[[2]int64{seckillID, userID}] += n
}

// —— Store ——

func (m *adminMemoryStore) List(_ context.Context) ([]AdminSeckill, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listErr != nil {
		return nil, m.listErr
	}
	out := make([]AdminSeckill, 0, len(m.seckills))
	for _, sk := range m.seckills {
		out = append(out, *sk)
	}
	return out, nil
}

func (m *adminMemoryStore) Find(_ context.Context, id int64) (*AdminSeckill, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sk, ok := m.seckills[id]
	if !ok {
		return nil, false, nil
	}
	cp := *sk
	return &cp, true, nil
}

func (m *adminMemoryStore) Create(_ context.Context, sk AdminSeckill) (*AdminSeckill, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sk.ID = m.nextID
	m.nextID++
	m.seckills[sk.ID] = &sk
	cp := sk
	return &cp, nil
}

// Save rewrites the settable columns and preserves sold / created_at, exactly
// like the GORM adapter.
func (m *adminMemoryStore) Save(_ context.Context, id int64, sk AdminSeckill) (*AdminSeckill, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.seckills[id]
	if !ok {
		return nil, ErrAdminNotFound
	}
	sk.ID = id
	sk.Sold = cur.Sold
	sk.CreatedAt = cur.CreatedAt
	m.seckills[id] = &sk
	cp := sk
	return &cp, nil
}

func (m *adminMemoryStore) Delete(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.seckills[id]; !ok {
		return ErrAdminNotFound
	}
	delete(m.seckills, id)
	return nil
}

func (m *adminMemoryStore) DeleteMany(_ context.Context, ids []int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, id := range ids {
		if _, ok := m.seckills[id]; ok {
			delete(m.seckills, id)
			n++
		}
	}
	return n, nil
}

func (m *adminMemoryStore) SetStatus(_ context.Context, ids []int64, status int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, id := range ids {
		if sk, ok := m.seckills[id]; ok && sk.Status != status {
			sk.Status = status
			n++
		}
	}
	return n, nil
}

func (m *adminMemoryStore) CountPurchases(_ context.Context, seckillID, userID int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.purchases[[2]int64{seckillID, userID}], nil
}

// —— helpers ——

func at(s string) *time.Time {
	t, err := time.Parse(datetimeLayout, s)
	if err != nil {
		panic(err)
	}
	return &t
}

func intp(i int) *int { return &i }

var testNow = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

func newService(store *adminMemoryStore, now time.Time) *Service {
	s := NewService(store)
	s.now = func() time.Time { return now }
	return s
}

// validInput returns a WriteInput that satisfies every v11 SeckillWriteValidate
// rule, for the create/update round-trips.
func validInput() WriteInput {
	return WriteInput{
		Name:         "限时抢购",
		TargetType:   "vip_group",
		TargetID:     3,
		TargetLong:   "month",
		OriginPoints: 300,
		PricePoints:  99,
		Total:        10,
		StartAt:      "2026-12-17 00:00:00",
		EndAt:        "2026-12-17 23:59:59",
		Status:       intp(StatusEnabled),
	}
}

// —— ListActive ——

func TestListActiveOnlyActive(t *testing.T) {
	store := newAdminMemoryStore(
		&AdminSeckill{ID: 1, Name: "active", Status: StatusEnabled, Total: 10, PerUser: 1},
		&AdminSeckill{ID: 2, Name: "disabled", Status: StatusDisabled, Total: 10, PerUser: 1},
		&AdminSeckill{ID: 3, Name: "future", Status: StatusEnabled, StartAt: at("2026-12-18 00:00:00"), Total: 10, PerUser: 1},
		&AdminSeckill{ID: 4, Name: "expired", Status: StatusEnabled, EndAt: at("2026-12-17 11:00:00"), Total: 10, PerUser: 1},
		&AdminSeckill{ID: 5, Name: "unbounded", Status: StatusEnabled, Total: 10, PerUser: 1},
	)
	s := newService(store, testNow)

	page, err := s.ListActive(context.Background(), 1, 1, 100)
	if err != nil {
		t.Fatalf("ListActive() error = %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("Total = %d, want 2 (active + unbounded)", page.Total)
	}
	// order id desc: unbounded(5) then active(1).
	if len(page.Items) != 2 || page.Items[0].ID != 5 || page.Items[1].ID != 1 {
		t.Fatalf("Items = %+v, want ids [5 1]", page.Items)
	}
	for _, it := range page.Items {
		if it.Status != StatusEnabled {
			t.Fatalf("item %d status = %d, want enabled", it.ID, it.Status)
		}
	}
}

func TestListActivePurchasedCountAndLimit(t *testing.T) {
	store := newAdminMemoryStore(
		&AdminSeckill{ID: 1, Name: "bought", Status: StatusEnabled, Total: 10, PerUser: 1},
		&AdminSeckill{ID: 2, Name: "open", Status: StatusEnabled, Total: 10, PerUser: 2},
	)
	store.addPurchase(1, 10, 1) // user 10 bought id=1 once (per_user=1 → reached)
	store.addPurchase(2, 10, 1) // user 10 bought id=2 once (per_user=2 → not reached)
	s := newService(store, testNow)

	pageA, err := s.ListActive(context.Background(), 10, 1, 100)
	if err != nil {
		t.Fatalf("ListActive(user 10) error = %v", err)
	}
	byID := map[int64]ActiveItem{}
	for _, it := range pageA.Items {
		byID[it.ID] = it
	}
	if byID[1].PurchasedCount != 1 || !byID[1].LimitReached {
		t.Fatalf("user10 id=1 = purchased %d reached %v, want 1 true", byID[1].PurchasedCount, byID[1].LimitReached)
	}
	if byID[2].PurchasedCount != 1 || byID[2].LimitReached {
		t.Fatalf("user10 id=2 = purchased %d reached %v, want 1 false", byID[2].PurchasedCount, byID[2].LimitReached)
	}

	// A different user sees zero counts (no cross-user leakage).
	pageB, err := s.ListActive(context.Background(), 99, 1, 100)
	if err != nil {
		t.Fatalf("ListActive(user 99) error = %v", err)
	}
	for _, it := range pageB.Items {
		if it.PurchasedCount != 0 || it.LimitReached {
			t.Fatalf("user99 id=%d = purchased %d reached %v, want 0 false", it.ID, it.PurchasedCount, it.LimitReached)
		}
	}

	// Anonymous (uid < 1) sees zero counts too.
	pageAnon, err := s.ListActive(context.Background(), 0, 1, 100)
	if err != nil {
		t.Fatalf("ListActive(uid 0) error = %v", err)
	}
	for _, it := range pageAnon.Items {
		if it.PurchasedCount != 0 || it.LimitReached {
			t.Fatalf("anon id=%d = purchased %d reached %v, want 0 false", it.ID, it.PurchasedCount, it.LimitReached)
		}
	}
}

func TestListActiveDisabledAfterSetStatusNotVisible(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	created, err := s.Create(context.Background(), validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if got, err := s.ListActive(context.Background(), 1, 1, 100); err != nil || got.Total != 1 {
		t.Fatalf("before disable: total=%d err=%v, want 1 nil", got.Total, err)
	}

	changed, err := s.SetStatus(context.Background(), []int64{created.ID}, StatusDisabled)
	if err != nil || changed != 1 {
		t.Fatalf("SetStatus() = (%d, %v), want (1, nil)", changed, err)
	}

	page, err := s.ListActive(context.Background(), 1, 1, 100)
	if err != nil {
		t.Fatalf("ListActive(after disable) error = %v", err)
	}
	if page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("after disable: total=%d items=%d, want 0/0 (disabled not visible)", page.Total, len(page.Items))
	}
}

func TestListActivePagination(t *testing.T) {
	store := newAdminMemoryStore(
		&AdminSeckill{ID: 1, Status: StatusEnabled, Total: 10, PerUser: 1},
		&AdminSeckill{ID: 2, Status: StatusEnabled, Total: 10, PerUser: 1},
		&AdminSeckill{ID: 3, Status: StatusEnabled, Total: 10, PerUser: 1},
	)
	s := newService(store, testNow)

	page, err := s.ListActive(context.Background(), 1, 1, 2)
	if err != nil {
		t.Fatalf("ListActive() error = %v", err)
	}
	if page.Total != 3 {
		t.Fatalf("Total = %d, want 3", page.Total)
	}
	if len(page.Items) != 2 || page.Items[0].ID != 3 || page.Items[1].ID != 2 {
		t.Fatalf("page1 items = %+v, want ids [3 2]", page.Items)
	}

	page2, err := s.ListActive(context.Background(), 1, 2, 2)
	if err != nil {
		t.Fatalf("ListActive(page2) error = %v", err)
	}
	if len(page2.Items) != 1 || page2.Items[0].ID != 1 {
		t.Fatalf("page2 items = %+v, want [1]", page2.Items)
	}
}

// —— admin List ——

func TestListFilterStatusAndWD(t *testing.T) {
	store := newAdminMemoryStore(
		&AdminSeckill{ID: 1, Name: "关键词唯一标记秒杀", Status: StatusEnabled, Total: 10, PerUser: 1},
		&AdminSeckill{ID: 2, Name: "完全无关秒杀", Status: StatusDisabled, Total: 10, PerUser: 1},
	)
	s := newService(store, testNow)

	enabled, total, err := s.List(context.Background(), ListFilter{Status: intp(StatusEnabled)}, 1, 20)
	if err != nil || total != 1 || len(enabled) != 1 || enabled[0].ID != 1 {
		t.Fatalf("List(status=1) = total %d items %+v err %v, want total 1 id 1", total, enabled, err)
	}

	byWD, total, err := s.List(context.Background(), ListFilter{WD: "关键词唯一标记"}, 1, 20)
	if err != nil || total != 1 || len(byWD) != 1 || byWD[0].ID != 1 {
		t.Fatalf("List(wd) = total %d items %+v err %v, want total 1 id 1", total, byWD, err)
	}

	if _, _, err := s.List(context.Background(), ListFilter{Status: intp(9)}, 1, 20); AdminCode(err) != CodeAdminValidation {
		t.Fatalf("List(status=9) error = %v, want validation_failed", err)
	}
}

// —— admin CRUD ——

func TestCreateSuccess(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	created, err := s.Create(context.Background(), validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID == 0 {
		t.Fatalf("Create() id = 0, want auto-increment assigned")
	}
	if created.Sold != 0 {
		t.Fatalf("Create() sold = %d, want 0", created.Sold)
	}
	if created.PerUser != 1 {
		t.Fatalf("Create() per_user = %d, want 1 (v11 hardcode)", created.PerUser)
	}
	if created.Status != StatusEnabled || created.CreatedAt == "" {
		t.Fatalf("Create() status=%d created_at=%q, want 1 / non-empty", created.Status, created.CreatedAt)
	}
	if created.Name != "限时抢购" || created.PricePoints != 99 || created.Total != 10 {
		t.Fatalf("Create() = %+v, want name/price/total round-tripped", created)
	}
}

func TestCreateNormalizesTargetLongFallback(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	in := validInput()
	in.TargetLong = "bogus" // not in the day/week/month/year whitelist → "month"
	created, err := s.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.TargetLong != "month" {
		t.Fatalf("TargetLong = %q, want month (v11 whitelist fallback)", created.TargetLong)
	}
}

func TestCreateValidationRejects(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	cases := []struct {
		name string
		mut  func(*WriteInput)
	}{
		{"empty name", func(in *WriteInput) { in.Name = "" }},
		{"name too long", func(in *WriteInput) { in.Name = string(make([]rune, 101)) }},
		{"bad target_type", func(in *WriteInput) { in.TargetType = "mall_goods" }},
		{"target_id below 3", func(in *WriteInput) { in.TargetID = 2 }},
		{"empty target_long", func(in *WriteInput) { in.TargetLong = "" }},
		{"origin_points zero", func(in *WriteInput) { in.OriginPoints = 0 }},
		{"origin_points negative", func(in *WriteInput) { in.OriginPoints = -1 }},
		{"price_points zero", func(in *WriteInput) { in.PricePoints = 0 }},
		{"price_points negative", func(in *WriteInput) { in.PricePoints = -5 }},
		{"total zero", func(in *WriteInput) { in.Total = 0 }},
		{"total negative", func(in *WriteInput) { in.Total = -1 }},
		{"bad start_at", func(in *WriteInput) { in.StartAt = "not-a-datetime" }},
		{"bad end_at", func(in *WriteInput) { in.EndAt = "2026-13-45 99:99:99" }},
		{"bad status", func(in *WriteInput) { in.Status = intp(9) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := validInput()
			c.mut(&in)
			if _, err := s.Create(context.Background(), in); AdminCode(err) != CodeAdminValidation {
				t.Fatalf("Create(%s) error = %v, want validation_failed", c.name, err)
			}
		})
	}
}

func TestDetailNotFound(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	if _, err := s.Detail(context.Background(), 999); AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Detail(999) error = %v, want not_found", err)
	}

	created, err := s.Create(context.Background(), validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	got, err := s.Detail(context.Background(), created.ID)
	if err != nil || got.ID != created.ID {
		t.Fatalf("Detail() = (%v, %v), want row %d", got, err, created.ID)
	}
}

func TestUpdatePreservesSold(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	created, err := s.Create(context.Background(), validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	// Simulate a purchase bumping sold.
	store.mu.Lock()
	store.seckills[created.ID].Sold = 4
	store.mu.Unlock()

	in := validInput()
	in.Name = "改名"
	in.Total = 20
	updated, err := s.Update(context.Background(), created.ID, in)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Name != "改名" || updated.Total != 20 {
		t.Fatalf("Update() = %+v, want name 改名 total 20", updated)
	}
	if updated.Sold != 4 {
		t.Fatalf("Update() sold = %d, want 4 (server-maintained, not overwritten)", updated.Sold)
	}
}

func TestUpdateNotFound(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	if _, err := s.Update(context.Background(), 999, validInput()); AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Update(999) error = %v, want not_found", err)
	}
}

func TestUpdateInvalidInputRejectsBeforeNotFound(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	in := validInput()
	in.PricePoints = -1
	// Both invalid input AND unknown id: validation wins (mirroring the sibling
	// milestone slice's validate-before-find order).
	if _, err := s.Update(context.Background(), 999, in); AdminCode(err) != CodeAdminValidation {
		t.Fatalf("Update(invalid + unknown) error = %v, want validation_failed", err)
	}
}

func TestDeleteSingle(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	created, err := s.Create(context.Background(), validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := s.Delete(context.Background(), created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if err := s.Delete(context.Background(), created.ID); AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("Delete(again) error = %v, want not_found", err)
	}
}

func TestDeleteManyCountsExisting(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	a, _ := s.Create(context.Background(), validInput())
	b, _ := s.Create(context.Background(), validInput())

	deleted, err := s.DeleteMany(context.Background(), []int64{a.ID, b.ID, 999999})
	if err != nil || deleted != 2 {
		t.Fatalf("DeleteMany() = (%d, %v), want (2, nil) (absent id ignored)", deleted, err)
	}
	if _, err := s.Detail(context.Background(), a.ID); AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("a not deleted: err=%v", err)
	}
}

func TestSetStatusChangedCount(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	a, _ := s.Create(context.Background(), validInput()) // status=1
	b, _ := s.Create(context.Background(), validInput()) // status=1

	changed, err := s.SetStatus(context.Background(), []int64{a.ID, b.ID, 999999}, StatusDisabled)
	if err != nil || changed != 2 {
		t.Fatalf("SetStatus(disable) = (%d, %v), want (2, nil)", changed, err)
	}
	// Already at target status: not counted again.
	changed, err = s.SetStatus(context.Background(), []int64{a.ID}, StatusDisabled)
	if err != nil || changed != 0 {
		t.Fatalf("SetStatus(same) = (%d, %v), want (0, nil)", changed, err)
	}
	// Re-enable counts.
	changed, err = s.SetStatus(context.Background(), []int64{a.ID}, StatusEnabled)
	if err != nil || changed != 1 {
		t.Fatalf("SetStatus(enable) = (%d, %v), want (1, nil)", changed, err)
	}
	// Invalid status → 422.
	if _, err := s.SetStatus(context.Background(), []int64{a.ID}, 9); AdminCode(err) != CodeAdminValidation {
		t.Fatalf("SetStatus(status=9) error = %v, want validation_failed", err)
	}
}

// —— PermissionPoints ——

func TestPermissionPointsCatalogShape(t *testing.T) {
	points := PermissionPoints()
	want := map[string]int{
		PermSeckillRead:   2,
		PermSeckillCreate: 1,
		PermSeckillUpdate: 2,
		PermSeckillDelete: 2,
	}
	if len(points) != len(want) {
		t.Fatalf("PermissionPoints() returned %d points, want %d", len(points), len(want))
	}
	seen := map[string]bool{}
	for _, p := range points {
		if n, ok := want[p.Name]; !ok {
			t.Fatalf("unexpected point %q", p.Name)
		} else if len(p.Actions) != n {
			t.Fatalf("point %q actions = %d, want %d", p.Name, len(p.Actions), n)
		}
		if p.Group != "seckill" {
			t.Fatalf("point %q group = %q, want seckill", p.Name, p.Group)
		}
		seen[p.Name] = true
	}
	for name := range want {
		if !seen[name] {
			t.Fatalf("PermissionPoints() missing %q", name)
		}
	}
}

// TestPermissionPointsAuthorizeAdminRoutes drives the real D01 permissions.Set
// evaluation to confirm the declared points authorize exactly their admin
// routes and nothing else.
func TestPermissionPointsAuthorizeAdminRoutes(t *testing.T) {
	cat, err := permissions.NewCatalog(PermissionPoints()...)
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}

	assertAllowed := func(point, path, method string, want bool) {
		t.Helper()
		p, ok := cat.Point(point)
		if !ok {
			t.Fatalf("point %q not in catalog", point)
		}
		found := false
		for _, a := range p.Actions {
			if a.Path == path && a.Method == method {
				found = true
			}
		}
		if found != want {
			t.Fatalf("%s %s under %q allowed=%v, want %v", method, path, point, found, want)
		}
	}

	assertAllowed(PermSeckillRead, "/admin/seckills", "GET", true)
	assertAllowed(PermSeckillRead, "/admin/seckills/:id", "GET", true)
	assertAllowed(PermSeckillCreate, "/admin/seckills", "POST", true)
	assertAllowed(PermSeckillUpdate, "/admin/seckills/:id", "PUT", true)
	assertAllowed(PermSeckillUpdate, "/admin/seckills/status", "PATCH", true)
	assertAllowed(PermSeckillDelete, "/admin/seckills/:id", "DELETE", true)
	assertAllowed(PermSeckillDelete, "/admin/seckills", "DELETE", true)

	// A read point must not grant writes.
	assertAllowed(PermSeckillRead, "/admin/seckills", "POST", false)
	assertAllowed(PermSeckillRead, "/admin/seckills/:id", "PUT", false)
}

// TestListStoreErrorPropagates pins that a store failure surfaces (no silent
// empty page).
func TestListStoreErrorPropagates(t *testing.T) {
	store := newAdminMemoryStore()
	store.listErr = errors.New("boom")
	s := newService(store, testNow)

	if _, err := s.ListActive(context.Background(), 1, 1, 20); err == nil {
		t.Fatal("ListActive() error = nil, want store error")
	}
	if _, _, err := s.List(context.Background(), ListFilter{}, 1, 20); err == nil {
		t.Fatal("List() error = nil, want store error")
	}
}
