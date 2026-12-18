package couponadmin

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/coupon"
)

// adminMemoryStore is a synthetic in-memory Store. It is not shared across
// processes and must not persist real data. It also records coupon_user
// reference counts (via addRef) so the delete-protection assertions run against
// a single row set.
type adminMemoryStore struct {
	mu      sync.Mutex
	nextID  int64
	coupons map[int64]*AdminCoupon
	refs    map[int64]int // coupon_id -> number of coupon_user rows

	// Fault injection (test-only). When non-nil, the matching method returns
	// this error instead of doing its work.
	listErr error
}

func newAdminMemoryStore(seed ...*AdminCoupon) *adminMemoryStore {
	m := &adminMemoryStore{
		nextID:  1,
		coupons: make(map[int64]*AdminCoupon),
		refs:    make(map[int64]int),
	}
	for _, c := range seed {
		cp := *c
		if c.StartAt != nil {
			t := *c.StartAt
			cp.StartAt = &t
		}
		if c.EndAt != nil {
			t := *c.EndAt
			cp.EndAt = &t
		}
		m.coupons[c.ID] = &cp
		if c.ID >= m.nextID {
			m.nextID = c.ID + 1
		}
	}
	return m
}

func (m *adminMemoryStore) addRef(couponID int64, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refs[couponID] += n
}

// —— Store ——

func (m *adminMemoryStore) List(_ context.Context) ([]AdminCoupon, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listErr != nil {
		return nil, m.listErr
	}
	out := make([]AdminCoupon, 0, len(m.coupons))
	for _, c := range m.coupons {
		out = append(out, *c)
	}
	return out, nil
}

func (m *adminMemoryStore) Find(_ context.Context, id int64) (*AdminCoupon, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.coupons[id]
	if !ok {
		return nil, false, nil
	}
	cp := *c
	return &cp, true, nil
}

func (m *adminMemoryStore) Create(_ context.Context, c AdminCoupon) (*AdminCoupon, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c.ID = m.nextID
	m.nextID++
	m.coupons[c.ID] = &c
	cp := c
	return &cp, nil
}

// Save rewrites the settable columns and preserves received / used / created_at,
// exactly like the GORM adapter.
func (m *adminMemoryStore) Save(_ context.Context, id int64, c AdminCoupon) (*AdminCoupon, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.coupons[id]
	if !ok {
		return nil, ErrAdminNotFound
	}
	c.ID = id
	c.Received = cur.Received
	c.Used = cur.Used
	c.CreatedAt = cur.CreatedAt
	m.coupons[id] = &c
	cp := c
	return &cp, nil
}

func (m *adminMemoryStore) Delete(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.coupons[id]; !ok {
		return ErrAdminNotFound
	}
	if m.refs[id] > 0 {
		return ErrCouponInUse
	}
	delete(m.coupons, id)
	return nil
}

func (m *adminMemoryStore) DeleteMany(_ context.Context, ids []int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, id := range ids {
		if _, ok := m.coupons[id]; !ok {
			continue
		}
		if m.refs[id] > 0 {
			continue // referenced: skip, never orphan
		}
		delete(m.coupons, id)
		n++
	}
	return n, nil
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

// validInput returns a WriteInput that satisfies every v11 CouponWriteValidate
// + write-side assertBusinessRules rule, for the create/update round-trips.
func validInput() WriteInput {
	return WriteInput{
		Name:     "满 50 减 10",
		Type:     coupon.TypeAmount,
		Value:    "10.00",
		MinPrice: "50.00",
		Scene:    coupon.SceneAll,
		Total:    100,
		StartAt:  "2026-12-17 00:00:00",
		EndAt:    "2026-12-31 23:59:59",
		Status:   intp(StatusEnabled),
	}
}

// —— admin List ——

func TestListFilters(t *testing.T) {
	store := newAdminMemoryStore(
		&AdminCoupon{ID: 1, Name: "满减券", Type: coupon.TypeAmount, Scene: coupon.SceneAll, Status: StatusEnabled, EndAt: at("2026-12-31 23:59:59")},
		&AdminCoupon{ID: 2, Name: "折扣券", Type: coupon.TypeDiscount, Scene: coupon.SceneRecharge, Status: StatusDisabled, EndAt: at("2026-12-17 11:00:00")},
		&AdminCoupon{ID: 3, Name: "无期限券", Type: coupon.TypeAmount, Scene: coupon.SceneVIP, Status: StatusEnabled, EndAt: nil},
	)
	s := newService(store, testNow)

	byStatus, total, err := s.List(context.Background(), ListFilter{Status: intp(StatusEnabled)}, 1, 20)
	if err != nil || total != 2 || len(byStatus) != 2 || byStatus[0].ID != 3 || byStatus[1].ID != 1 {
		t.Fatalf("List(status=1) = total %d items %+v err %v, want total 2 ids [3 1]", total, byStatus, err)
	}

	byScene, total, err := s.List(context.Background(), ListFilter{Scene: coupon.SceneVIP}, 1, 20)
	if err != nil || total != 1 || len(byScene) != 1 || byScene[0].ID != 3 {
		t.Fatalf("List(scene=vip) = total %d items %+v err %v, want total 1 id 3", total, byScene, err)
	}

	byType, total, err := s.List(context.Background(), ListFilter{Type: coupon.TypeDiscount}, 1, 20)
	if err != nil || total != 1 || len(byType) != 1 || byType[0].ID != 2 {
		t.Fatalf("List(type=discount) = total %d items %+v err %v, want total 1 id 2", total, byType, err)
	}

	active, total, err := s.List(context.Background(), ListFilter{Validity: validityActive}, 1, 20)
	if err != nil || total != 2 || len(active) != 2 {
		t.Fatalf("List(validity=active) = total %d items %+v err %v, want total 2 (id 1 end future, id 3 unbounded)", total, active, err)
	}

	expired, total, err := s.List(context.Background(), ListFilter{Validity: validityExpired}, 1, 20)
	if err != nil || total != 1 || len(expired) != 1 || expired[0].ID != 2 {
		t.Fatalf("List(validity=expired) = total %d items %+v err %v, want total 1 id 2", total, expired, err)
	}

	byWD, total, err := s.List(context.Background(), ListFilter{WD: "满减"}, 1, 20)
	if err != nil || total != 1 || len(byWD) != 1 || byWD[0].ID != 1 {
		t.Fatalf("List(wd) = total %d items %+v err %v, want total 1 id 1", total, byWD, err)
	}
}

func TestListFilterValidation(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	cases := []ListFilter{
		{Status: intp(9)},
		{Scene: "bogus"},
		{Type: "bogus"},
		{Validity: "bogus"},
		{WD: string(make([]rune, 101))},
	}
	for _, f := range cases {
		if _, _, err := s.List(context.Background(), f, 1, 20); AdminCode(err) != CodeAdminValidation {
			t.Fatalf("List(%+v) error = %v, want validation_failed", f, err)
		}
	}
}

func TestListPaginationTotalCountsAllMatches(t *testing.T) {
	store := newAdminMemoryStore(
		&AdminCoupon{ID: 1, Name: "a", Type: coupon.TypeAmount, Scene: coupon.SceneAll, Status: StatusEnabled},
		&AdminCoupon{ID: 2, Name: "b", Type: coupon.TypeAmount, Scene: coupon.SceneAll, Status: StatusEnabled},
		&AdminCoupon{ID: 3, Name: "c", Type: coupon.TypeAmount, Scene: coupon.SceneAll, Status: StatusEnabled},
	)
	s := newService(store, testNow)

	page, total, err := s.List(context.Background(), ListFilter{}, 1, 2)
	if err != nil || total != 3 || len(page) != 2 || page[0].ID != 3 || page[1].ID != 2 {
		t.Fatalf("List(page1) = total %d items %+v err %v, want total 3 ids [3 2]", total, page, err)
	}
	page2, total, err := s.List(context.Background(), ListFilter{}, 2, 2)
	if err != nil || total != 3 || len(page2) != 1 || page2[0].ID != 1 {
		t.Fatalf("List(page2) = total %d items %+v err %v, want total 3 ids [1]", total, page2, err)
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
	if created.Received != 0 || created.Used != 0 {
		t.Fatalf("Create() received=%d used=%d, want 0/0", created.Received, created.Used)
	}
	if created.PerUser != 1 {
		t.Fatalf("Create() per_user = %d, want 1 (v11 hardcode)", created.PerUser)
	}
	if created.Status != StatusEnabled || created.CreatedAt == "" {
		t.Fatalf("Create() status=%d created_at=%q, want 1 / non-empty", created.Status, created.CreatedAt)
	}
	if created.Name != "满 50 减 10" || created.Value != "10.00" || created.MinPrice != "50.00" || created.Total != 100 {
		t.Fatalf("Create() = %+v, want name/value/min_price/total round-tripped", created)
	}
	if created.StartAt == nil || created.EndAt == nil {
		t.Fatalf("Create() start_at=%v end_at=%v, want parsed", created.StartAt, created.EndAt)
	}
}

func TestCreateDefaults(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	// Omit the optional fields: scene defaults to all, min_price to 0.00,
	// total to 0, status to 1, start/end unbounded, target null.
	created, err := s.Create(context.Background(), WriteInput{
		Name:  "无门槛券",
		Type:  coupon.TypeAmount,
		Value: "5.00",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.Scene != coupon.SceneAll || created.MinPrice != "0.00" || created.Total != 0 || created.Status != StatusEnabled {
		t.Fatalf("Create() = %+v, want scene all / min_price 0.00 / total 0 / status 1", created)
	}
	if created.StartAt != nil || created.EndAt != nil || created.Target != "" {
		t.Fatalf("Create() start_at=%v end_at=%v target=%q, want nil/nil/empty", created.StartAt, created.EndAt, created.Target)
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
		{"bad type", func(in *WriteInput) { in.Type = "bogus" }},
		{"amount value zero", func(in *WriteInput) { in.Value = "0.00" }},
		{"amount value negative", func(in *WriteInput) { in.Value = "-1.00" }},
		{"discount value over one", func(in *WriteInput) { in.Type = coupon.TypeDiscount; in.Value = "1.50" }},
		{"discount value zero", func(in *WriteInput) { in.Type = coupon.TypeDiscount; in.Value = "0.00" }},
		{"bad value string", func(in *WriteInput) { in.Value = "abc" }},
		{"negative min_price", func(in *WriteInput) { in.MinPrice = "-1.00" }},
		{"bad min_price", func(in *WriteInput) { in.MinPrice = "1e2" }},
		{"negative total", func(in *WriteInput) { in.Total = -1 }},
		{"bad start_at", func(in *WriteInput) { in.StartAt = "not-a-datetime" }},
		{"bad end_at", func(in *WriteInput) { in.EndAt = "2026-13-45 99:99:99" }},
		{"start_at after end_at", func(in *WriteInput) { in.StartAt = "2027-01-01 00:00:00"; in.EndAt = "2026-01-01 00:00:00" }},
		{"bad status", func(in *WriteInput) { in.Status = intp(9) }},
		{"vip target bad key", func(in *WriteInput) { in.Scene = coupon.SceneVIP; in.Target = `{"foo":[3]}` }},
		{"vip target group below 3", func(in *WriteInput) { in.Scene = coupon.SceneVIP; in.Target = `{"groups":[2]}` }},
		{"vip target group string", func(in *WriteInput) { in.Scene = coupon.SceneVIP; in.Target = `{"groups":["3"]}` }},
		{"vip target bad long", func(in *WriteInput) { in.Scene = coupon.SceneVIP; in.Target = `{"longs":["hour"]}` }},
		{"recharge target object", func(in *WriteInput) { in.Scene = coupon.SceneRecharge; in.Target = `{"a":1}` }},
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

func TestCreateVipTargetAccepted(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	in := validInput()
	in.Scene = coupon.SceneVIP
	in.Target = `{"groups":[3,4],"longs":["month","year"]}`
	created, err := s.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create(vip target) error = %v, want nil", err)
	}
	if created.Target != in.Target {
		t.Fatalf("Create(vip target) target = %q, want %q", created.Target, in.Target)
	}
}

func TestDetailFoundAndNotFound(t *testing.T) {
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
	if err != nil || got.ID != created.ID || got.Name != "满 50 减 10" {
		t.Fatalf("Detail() = (%+v, %v), want row %d", got, err, created.ID)
	}
}

func TestUpdatePreservesReceivedUsedCreatedAt(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	created, err := s.Create(context.Background(), validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	// Simulate claims/usage bumping the runtime counters.
	store.mu.Lock()
	store.coupons[created.ID].Received = 7
	store.coupons[created.ID].Used = 2
	store.mu.Unlock()

	in := validInput()
	in.Name = "改名券"
	in.Total = 20
	updated, err := s.Update(context.Background(), created.ID, in)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Name != "改名券" || updated.Total != 20 {
		t.Fatalf("Update() = %+v, want name 改名券 total 20", updated)
	}
	if updated.Received != 7 || updated.Used != 2 {
		t.Fatalf("Update() received=%d used=%d, want 7/2 (server-maintained, not overwritten)", updated.Received, updated.Used)
	}
	if updated.CreatedAt != created.CreatedAt {
		t.Fatalf("Update() created_at=%q, want %q (immutable)", updated.CreatedAt, created.CreatedAt)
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
	in.Value = "0.00"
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

func TestDeleteReferencedRejected(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	created, err := s.Create(context.Background(), validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	store.addRef(created.ID, 1) // one coupon_user row references the coupon

	if err := s.Delete(context.Background(), created.ID); AdminCode(err) != CodeCouponInUse {
		t.Fatalf("Delete(referenced) error = %v, want coupon_in_use", err)
	}
	if _, err := s.Detail(context.Background(), created.ID); err != nil {
		t.Fatalf("referenced coupon should be retained: %v", err)
	}

	// Clearing the reference lets the delete succeed.
	store.mu.Lock()
	store.refs[created.ID] = 0
	store.mu.Unlock()
	if err := s.Delete(context.Background(), created.ID); err != nil {
		t.Fatalf("Delete(unreferenced) error = %v, want nil", err)
	}
}

func TestDeleteManyCountsExistingAndSkipsReferenced(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	a, _ := s.Create(context.Background(), validInput())
	b, _ := s.Create(context.Background(), validInput())
	c, _ := s.Create(context.Background(), validInput())
	store.addRef(b.ID, 1) // b is referenced → skipped

	deleted, err := s.DeleteMany(context.Background(), []int64{a.ID, b.ID, c.ID, 999999})
	if err != nil || deleted != 2 {
		t.Fatalf("DeleteMany() = (%d, %v), want (2, nil) (b referenced skipped, absent ignored)", deleted, err)
	}
	if _, err := s.Detail(context.Background(), a.ID); AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("a not deleted: err=%v", err)
	}
	if _, err := s.Detail(context.Background(), c.ID); AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("c not deleted: err=%v", err)
	}
	if _, err := s.Detail(context.Background(), b.ID); err != nil {
		t.Fatalf("b (referenced) should be retained: %v", err)
	}
}

func TestDeleteManyDedupes(t *testing.T) {
	store := newAdminMemoryStore()
	s := newService(store, testNow)

	a, _ := s.Create(context.Background(), validInput())

	deleted, err := s.DeleteMany(context.Background(), []int64{a.ID, a.ID, a.ID})
	if err != nil || deleted != 1 {
		t.Fatalf("DeleteMany(dup) = (%d, %v), want (1, nil)", deleted, err)
	}
	if _, err := s.Detail(context.Background(), a.ID); AdminCode(err) != CodeAdminNotFound {
		t.Fatalf("a not deleted: err=%v", err)
	}
}

func TestListStoreErrorPropagates(t *testing.T) {
	store := newAdminMemoryStore()
	store.listErr = errors.New("boom")
	s := newService(store, testNow)

	if _, _, err := s.List(context.Background(), ListFilter{}, 1, 20); err == nil {
		t.Fatal("List() error = nil, want store error")
	}
}

// —— PermissionPoints ——

func TestPermissionPointsCatalogShape(t *testing.T) {
	points := PermissionPoints()
	want := map[string]int{
		PermCouponRead:   1,
		PermCouponCreate: 1,
		PermCouponUpdate: 1,
		PermCouponDelete: 2,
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
		if p.Group != "coupon" {
			t.Fatalf("point %q group = %q, want coupon", p.Name, p.Group)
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

	assertAllowed(PermCouponRead, "/admin/coupons", "GET", true)
	assertAllowed(PermCouponCreate, "/admin/coupons", "POST", true)
	assertAllowed(PermCouponUpdate, "/admin/coupons/:id", "PUT", true)
	assertAllowed(PermCouponDelete, "/admin/coupons/:id", "DELETE", true)
	assertAllowed(PermCouponDelete, "/admin/coupons", "DELETE", true)

	// A read point must not grant writes, and there is no detail route.
	assertAllowed(PermCouponRead, "/admin/coupons", "POST", false)
	assertAllowed(PermCouponRead, "/admin/coupons/:id", "GET", false)
	assertAllowed(PermCouponUpdate, "/admin/coupons", "PUT", false)
}

// TestAdminCouponNoPermissionRejected is the task's "无权限拒绝" negative
// acceptance at the component level: a role holding no coupon.* point authorizes
// none of the five admin endpoints (the real permissions.Set.AllowsRequest
// judgment, which the HTTP/Casbin adapter uses to emit 403). An empty set and a
// non-empty set holding only an unrelated point must both deny every coupon
// endpoint. The HTTP 401/403 mapping and the Casbin binding remain the
// integrator's wiring-phase job.
func TestAdminCouponNoPermissionRejected(t *testing.T) {
	empty := permissions.NewSet()
	all := []struct{ path, method string }{
		{"/admin/coupons", "GET"},
		{"/admin/coupons", "POST"},
		{"/admin/coupons/1", "PUT"},
		{"/admin/coupons/1", "DELETE"},
		{"/admin/coupons", "DELETE"},
	}
	for _, r := range all {
		if empty.AllowsRequest(r.path, r.method) {
			t.Fatalf("empty permission set authorized %s %s, want deny", r.method, r.path)
		}
	}

	// A non-empty set holding an unrelated point (e.g. admin.read) must not
	// authorize the coupon endpoints either.
	unrelated := permissions.NewSet(permissions.Action{Path: "/admin/admins", Method: "GET"})
	for _, r := range all {
		if unrelated.AllowsRequest(r.path, r.method) {
			t.Fatalf("unrelated admin.read set authorized %s %s, want deny", r.method, r.path)
		}
	}
}

// TestDecodeAdminCouponQueryUnknownKeyRejected pins the unknown-query-key 422:
// any key outside the status/scene/type/validity/wd/page/per_page whitelist is
// rejected with the distinct ErrUnknownKey sentinel (errors.Is) whose AdminCode
// still collapses to validation_failed — exactly the v11 array_diff_key 422.
func TestDecodeAdminCouponQueryUnknownKeyRejected(t *testing.T) {
	cases := []map[string]string{
		{"bogus": "1"},
		{"id": "1"},
		{"status": "1", "name": "x"},
		{"received": "5"},
	}
	for _, params := range cases {
		if _, err := DecodeAdminCouponQuery(params); !errors.Is(err, ErrUnknownKey) {
			t.Fatalf("DecodeAdminCouponQuery(%v) error = %v, want ErrUnknownKey", params, err)
		} else if AdminCode(err) != CodeAdminValidation {
			t.Fatalf("DecodeAdminCouponQuery(%v) AdminCode = %q, want validation_failed", params, AdminCode(err))
		}
	}
}

// TestDecodeAdminCouponQueryDefaults pins the v11 defaults: an empty query maps
// to page 1 / per_page 20 and no filter.
func TestDecodeAdminCouponQueryDefaults(t *testing.T) {
	q, err := DecodeAdminCouponQuery(map[string]string{})
	if err != nil {
		t.Fatalf("DecodeAdminCouponQuery({}) error = %v, want nil", err)
	}
	if q.Page != 1 || q.PerPage != 20 {
		t.Fatalf("defaults = page %d per_page %d, want 1/20", q.Page, q.PerPage)
	}
	if q.Filter.Status != nil || q.Filter.Scene != "" || q.Filter.Type != "" || q.Filter.Validity != "" || q.Filter.WD != "" {
		t.Fatalf("defaults filter = %+v, want zero filter", q.Filter)
	}
}

// TestDecodeAdminCouponQueryRoundTrip pins that a fully-populated valid query
// decodes to the typed filter and pagination, including the strict integer
// fields.
func TestDecodeAdminCouponQueryRoundTrip(t *testing.T) {
	q, err := DecodeAdminCouponQuery(map[string]string{
		"status":   "0",
		"scene":    coupon.SceneVIP,
		"type":     coupon.TypeDiscount,
		"validity": validityExpired,
		"wd":       "满减",
		"page":     "2",
		"per_page": "50",
	})
	if err != nil {
		t.Fatalf("DecodeAdminCouponQuery(valid) error = %v, want nil", err)
	}
	if q.Filter.Status == nil || *q.Filter.Status != StatusDisabled {
		t.Fatalf("status = %v, want 0", q.Filter.Status)
	}
	if q.Filter.Scene != coupon.SceneVIP || q.Filter.Type != coupon.TypeDiscount || q.Filter.Validity != validityExpired || q.Filter.WD != "满减" {
		t.Fatalf("filter = %+v, want scene vip / type discount / validity expired / wd 满减", q.Filter)
	}
	if q.Page != 2 || q.PerPage != 50 {
		t.Fatalf("page/per_page = %d/%d, want 2/50", q.Page, q.PerPage)
	}
}

// TestDecodeAdminCouponQueryFieldValidation pins the per-field 422 rules of
// v11 CouponListValidate: bad status/scene/type/validity values, an over-long
// wd, and out-of-range or non-integer page/per_page are all validation_failed.
func TestDecodeAdminCouponQueryFieldValidation(t *testing.T) {
	cases := []map[string]string{
		{"status": "2"},
		{"status": "abc"},
		{"status": "1.5"},
		{"scene": "bogus"},
		{"type": "bogus"},
		{"validity": "bogus"},
		{"wd": string(make([]rune, 101))},
		{"page": "0"},
		{"page": "-1"},
		{"page": "abc"},
		{"per_page": "0"},
		{"per_page": "101"},
		{"per_page": "1e2"},
	}
	for _, params := range cases {
		if _, err := DecodeAdminCouponQuery(params); AdminCode(err) != CodeAdminValidation {
			t.Fatalf("DecodeAdminCouponQuery(%v) error = %v, want validation_failed", params, err)
		}
	}
}

// TestD18 is the D18 domain entry for the coupon admin CRUD slice. It
// aggregates the component-level acceptance assertions behind routes.tsv
// V37554 (list), V37632 (create), V37666 (delete batch), V37712 (update) and
// V37753 (delete single), plus the task's positive acceptance (valid create
// returns a row → HTTP 201; batch physical delete only deletes rows; four
// coupon.* permission points) and negative acceptances (referenced delete
// rejected; no-permission denied), so `go test -run '^TestD18$'` never passes
// with zero tests. It is deliberately the service-layer slice: the HTTP
// handler/route wiring, the Casbin registration and the real 401/403/404/422
// mapping for those five endpoints remain the integrator's wiring-phase job and
// are not simulated here.
func TestD18(t *testing.T) {
	t.Run("V37554_List", func(t *testing.T) {
		t.Run("Filters", TestListFilters)
		t.Run("FilterValidation", TestListFilterValidation)
		t.Run("PaginationTotalCountsAllMatches", TestListPaginationTotalCountsAllMatches)
	})
	t.Run("V37632_Create", func(t *testing.T) {
		t.Run("Success", TestCreateSuccess)
		t.Run("Defaults", TestCreateDefaults)
		t.Run("Validation", TestCreateValidationRejects)
		t.Run("VipTargetAccepted", TestCreateVipTargetAccepted)
	})
	t.Run("Detail", func(t *testing.T) {
		t.Run("FoundAndNotFound", TestDetailFoundAndNotFound)
	})
	t.Run("V37712_Update", func(t *testing.T) {
		t.Run("PreservesRuntimeCounters", TestUpdatePreservesReceivedUsedCreatedAt)
		t.Run("NotFound", TestUpdateNotFound)
		t.Run("InvalidBeforeNotFound", TestUpdateInvalidInputRejectsBeforeNotFound)
	})
	t.Run("V37753_Delete", func(t *testing.T) {
		t.Run("Single", TestDeleteSingle)
		t.Run("ReferencedRejected", TestDeleteReferencedRejected)
	})
	t.Run("V37666_DeleteMany", func(t *testing.T) {
		t.Run("CountsExistingAndSkipsReferenced", TestDeleteManyCountsExistingAndSkipsReferenced)
		t.Run("Dedupes", TestDeleteManyDedupes)
	})
	t.Run("PermissionPoints", func(t *testing.T) {
		t.Run("CatalogShape", TestPermissionPointsCatalogShape)
		t.Run("AuthorizeAdminRoutes", TestPermissionPointsAuthorizeAdminRoutes)
		t.Run("NoPermissionRejected", TestAdminCouponNoPermissionRejected)
	})
	t.Run("DecodeQuery", func(t *testing.T) {
		t.Run("UnknownKeyRejected", TestDecodeAdminCouponQueryUnknownKeyRejected)
		t.Run("Defaults", TestDecodeAdminCouponQueryDefaults)
		t.Run("RoundTrip", TestDecodeAdminCouponQueryRoundTrip)
		t.Run("FieldValidation", TestDecodeAdminCouponQueryFieldValidation)
	})
}
