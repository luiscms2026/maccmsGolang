package milestone

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	milestonesvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/milestone"
	"github.com/gin-gonic/gin"
)

// ---- fakes --------------------------------------------------------------

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return f.id, f.set, f.err
}

// fakeStore is a synthetic in-memory milestonesvc.AdminStore. It never persists
// real data and is per-test. claims counts sign_milestone_log references per
// milestone id (the reference-protection input).
type fakeStore struct {
	mu         sync.Mutex
	nextID     int64
	milestones map[int64]*milestonesvc.AdminMilestone
	claims     map[int64]int

	// Fault injection (test-only).
	listErr   error
	findErr   error
	createErr error
	saveErr   error
	deleteErr error
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		nextID:     1,
		milestones: map[int64]*milestonesvc.AdminMilestone{},
		claims:     map[int64]int{},
	}
}

func (s *fakeStore) List(_ context.Context) ([]milestonesvc.AdminMilestone, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]milestonesvc.AdminMilestone, 0, len(s.milestones))
	for _, m := range s.milestones {
		out = append(out, *m)
	}
	return out, nil
}

func (s *fakeStore) Find(_ context.Context, id int64) (*milestonesvc.AdminMilestone, bool, error) {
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

func (s *fakeStore) Create(_ context.Context, m milestonesvc.AdminMilestone) (*milestonesvc.AdminMilestone, error) {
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

func (s *fakeStore) Save(_ context.Context, id int64, m milestonesvc.AdminMilestone) (*milestonesvc.AdminMilestone, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return nil, s.saveErr
	}
	if _, ok := s.milestones[id]; !ok {
		return nil, milestonesvc.ErrAdminNotFound
	}
	m.ID = id
	s.milestones[id] = &m
	cp := m
	return &cp, nil
}

// Delete implements the atomic AdminStore.Delete contract: existence check
// (ErrAdminNotFound) first, then the sign_milestone_log reference check
// (ErrMilestoneInUse), then the delete — all under one lock.
func (s *fakeStore) Delete(_ context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	if _, ok := s.milestones[id]; !ok {
		return milestonesvc.ErrAdminNotFound
	}
	if s.claims[id] > 0 {
		return milestonesvc.ErrMilestoneInUse
	}
	delete(s.milestones, id)
	return nil
}

func (s *fakeStore) seedMilestone(m milestonesvc.AdminMilestone) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.ID == 0 {
		m.ID = s.nextID
		s.nextID++
	}
	s.milestones[m.ID] = &m
}

func (s *fakeStore) seedClaim(milestoneID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claims[milestoneID]++
}

// failingService returns a fixed error from every method, simulating a storage
// failure for the 500 mapping test.
type failingService struct{ err error }

func (f failingService) List(context.Context, *int, int, int) ([]milestonesvc.AdminMilestone, int, error) {
	return nil, 0, f.err
}
func (f failingService) Detail(context.Context, int64) (*milestonesvc.AdminMilestone, error) {
	return nil, f.err
}
func (f failingService) Create(context.Context, milestonesvc.WriteInput) (*milestonesvc.AdminMilestone, error) {
	return nil, f.err
}
func (f failingService) Update(context.Context, int64, milestonesvc.WriteInput) (*milestonesvc.AdminMilestone, error) {
	return nil, f.err
}
func (f failingService) Delete(context.Context, int64) error { return f.err }

// ---- helpers ------------------------------------------------------------

var (
	readSet   = permissions.NewSet(signListAction, signDetailAction)
	createSet = permissions.NewSet(signCreateAction)
	updateSet = permissions.NewSet(signUpdateAction)
	deleteSet = permissions.NewSet(signDeleteAction)
	allSet    = permissions.NewSet(permissions.Wildcard)
)

func newAPI(seed ...milestonesvc.AdminMilestone) (*MilestoneAdminApi, *fakeStore) {
	store := newFakeStore()
	for _, m := range seed {
		store.seedMilestone(m)
	}
	return NewMilestoneAdminApi(milestonesvc.NewAdminService(store), fakeActor{id: 1, set: allSet}), store
}

func newRouter(api *MilestoneAdminApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitMilestoneAdminRouter(r.Group("/admin"), api)
	return r
}

type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

func errData(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

func seededRow(id int64, name string, days int, points int64, status int) milestonesvc.AdminMilestone {
	return milestonesvc.AdminMilestone{
		ID: id, Name: name, Days: days, Points: points,
		Icon: "keep.png", Description: "desc", Sort: 0, Status: status,
		CreatedAt: "2026-12-01 00:00:00", UpdatedAt: "2026-12-01 00:00:00",
	}
}

// ---- V36525 · GET /admin/sign/milestones (list) --------------------------

func TestListSuccessStructureAndOrder(t *testing.T) {
	store := newFakeStore()
	// Seed out of order: sort 2/days 3, sort 1/days 30, sort 1/days 7,
	// sort 2/days 1. Expected order: sort 1 (days 7 then 30), sort 2 (days 1 then 3).
	mk := func(id int64, days int, sort int) milestonesvc.AdminMilestone {
		m := seededRow(id, "m", days, 1, milestonesvc.StatusEnabled)
		m.Sort = sort
		return m
	}
	store.seedMilestone(mk(1, 3, 2))
	store.seedMilestone(mk(2, 30, 1))
	store.seedMilestone(mk(3, 7, 1))
	store.seedMilestone(mk(4, 1, 2))
	api := NewMilestoneAdminApi(milestonesvc.NewAdminService(store), fakeActor{id: 1, set: allSet})

	r := newRouter(api)
	w, env := do(t, r, http.MethodGet, "/admin/sign/milestones", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 4 {
		t.Fatalf("items = %#v, want 4", env.Data["items"])
	}
	// Order: sort asc, then days asc → ids 3 (1/7), 2 (1/30), 4 (2/1), 1 (2/3).
	want := []int64{3, 2, 4, 1}
	for i, id := range want {
		if got := items[i].(map[string]any)["id"].(float64); int64(got) != id {
			t.Fatalf("items[%d].id = %v, want %d (order %v)", i, got, id, want)
		}
	}
	pagination, ok := env.Data["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("pagination missing: %#v", env.Data)
	}
	if pagination["total"].(float64) != 4 || pagination["total_pages"].(float64) != 1 {
		t.Fatalf("pagination = %#v", pagination)
	}
	// First item must carry the full v11 format shape.
	first := items[0].(map[string]any)
	for _, k := range []string{"id", "name", "days", "points", "icon", "description", "sort", "status", "created_at", "updated_at"} {
		if _, present := first[k]; !present {
			t.Fatalf("list item missing field %q: %#v", k, first)
		}
	}
}

func TestListStatusFilterAndPagination(t *testing.T) {
	api, _ := newAPI(
		seededRow(1, "enabled-1", 1, 1, milestonesvc.StatusEnabled),
		seededRow(2, "disabled", 2, 1, milestonesvc.StatusDisabled),
		seededRow(3, "enabled-2", 3, 1, milestonesvc.StatusEnabled),
	)
	r := newRouter(api)

	_, env := do(t, r, http.MethodGet, "/admin/sign/milestones?status=1", "")
	items := env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("status=1 items = %#v, want 2", items)
	}
	pagination := env.Data["pagination"].(map[string]any)
	if pagination["total"].(float64) != 2 {
		t.Fatalf("status=1 total = %v, want 2", pagination["total"])
	}

	_, env = do(t, r, http.MethodGet, "/admin/sign/milestones?status=0", "")
	items = env.Data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"].(float64) != 2 {
		t.Fatalf("status=0 items = %#v, want [id 2]", items)
	}

	// Pagination: page 2 per_page 2 over 3 rows → 1 item.
	_, env = do(t, r, http.MethodGet, "/admin/sign/milestones?page=2&per_page=2", "")
	items = env.Data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("page=2 per_page=2 items = %#v, want 1", items)
	}
}

func TestListInvalidQuery(t *testing.T) {
	api, _ := newAPI(seededRow(1, "a", 1, 1, milestonesvc.StatusEnabled))
	r := newRouter(api)

	for _, q := range []string{"status=2", "status=abc", "status=-1", "page=0", "page=-1", "per_page=0", "per_page=101", "per_page=abc"} {
		w, env := do(t, r, http.MethodGet, "/admin/sign/milestones?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s status = %d, want 422", q, w.Code)
		}
		if errData(env) != "validation_failed" {
			t.Fatalf("%s error = %q, want validation_failed", q, errData(env))
		}
	}
}

func TestListRequiresReadPermission(t *testing.T) {
	api, _ := newAPI(seededRow(1, "a", 1, 1, milestonesvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: createSet} // create only, no read
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/sign/milestones", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

func TestListUnauthenticated(t *testing.T) {
	api, _ := newAPI()
	api.actor = fakeActor{id: 0, set: nil, err: errors.New("no token")}
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/sign/milestones", "")
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("status=%d error=%q, want 401 unauthorized", w.Code, errData(env))
	}
}

// ---- V36569 · POST /admin/sign/milestones (create) ------------------------

func TestCreateSucceedsWithDefaults(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/sign/milestones", `{"name":"连签 7 天","days":7,"points":100}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	data := env.Data
	if data["id"].(float64) <= 0 || data["name"] != "连签 7 天" || data["days"].(float64) != 7 || data["points"].(float64) != 100 {
		t.Fatalf("create response = %#v", data)
	}
	if data["icon"] != "" || data["description"] != "" || data["sort"].(float64) != 0 || data["status"].(float64) != 1 {
		t.Fatalf("create defaults = %#v, want icon/desc '' sort 0 status 1", data)
	}
	if data["created_at"] == "" || data["updated_at"] == "" {
		t.Fatalf("create timestamps empty: %#v", data)
	}
	if len(store.milestones) != 1 {
		t.Fatalf("store rows = %d, want 1", len(store.milestones))
	}
}

func TestCreateExplicitFields(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/sign/milestones",
		`{"name":"连签 3 天","days":3,"points":30,"status":0,"icon":"icon.png","description":"三天里程碑","sort":5}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["status"].(float64) != 0 || env.Data["icon"] != "icon.png" || env.Data["sort"].(float64) != 5 || env.Data["description"] != "三天里程碑" {
		t.Fatalf("create explicit = %#v", env.Data)
	}
	if len(store.milestones) != 1 {
		t.Fatalf("store rows = %d, want 1", len(store.milestones))
	}
}

func TestCreateInvalidInput(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	cases := []string{
		`{}`,                                                                // missing everything
		`{"days":7,"points":100}`,                                           // missing name
		`{"name":"x","points":100}`,                                         // missing days
		`{"name":"x","days":7}`,                                             // missing points
		`{"name":"","days":7,"points":100}`,                                 // empty name
		`{"name":"x","days":0,"points":100}`,                                // days below 1
		`{"name":"x","days":-1,"points":100}`,                               // days negative
		`{"name":"x","days":7,"points":-1}`,                                 // points negative
		`{"name":"x","days":"7","points":100}`,                              // days string
		`{"name":"x","days":7,"points":"100"}`,                              // points string
		`{"name":"x","days":7,"points":1.5}`,                                // points non-integer
		`{"name":123,"days":7,"points":100}`,                                // name not string
		`{"name":"x","days":7,"points":100,"status":2}`,                     // status out of range
		`{"name":"` + strings.Repeat("名", 101) + `","days":7,"points":100}`, // name too long
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/sign/milestones", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
	if len(store.milestones) != 0 {
		t.Fatalf("rejected creates wrote %d rows, want 0", len(store.milestones))
	}
}

func TestCreateRequiresCreatePermission(t *testing.T) {
	api, _ := newAPI()
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/sign/milestones", `{"name":"x","days":7,"points":100}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- V36605 · GET /admin/sign/milestones/:id (detail) ---------------------

func TestDetailSucceeds(t *testing.T) {
	api, _ := newAPI(seededRow(7, "连签 7 天", 7, 100, milestonesvc.StatusEnabled))
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/sign/milestones/7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["id"].(float64) != 7 || env.Data["name"] != "连签 7 天" || env.Data["days"].(float64) != 7 || env.Data["points"].(float64) != 100 {
		t.Fatalf("detail response = %#v", env.Data)
	}
}

func TestDetailNotFound(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/sign/milestones/99", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestDetailNonNumericID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/sign/milestones/abc", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestDetailRequiresReadPermission(t *testing.T) {
	api, _ := newAPI(seededRow(7, "连签 7 天", 7, 100, milestonesvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: permissions.NewSet(signListAction)} // list read only, no :id read
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/sign/milestones/7", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- V36638 · PUT /admin/sign/milestones/:id (update) ---------------------

func TestUpdatePartialPreservesUnsubmitted(t *testing.T) {
	api, _ := newAPI(seededRow(7, "连签 7 天", 7, 100, milestonesvc.StatusEnabled))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/sign/milestones/7", `{"days":9}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["days"].(float64) != 9 {
		t.Fatalf("days = %v, want 9", env.Data["days"])
	}
	if env.Data["name"] != "连签 7 天" || env.Data["points"].(float64) != 100 ||
		env.Data["icon"] != "keep.png" || env.Data["description"] != "desc" ||
		env.Data["status"].(float64) != 1 || env.Data["sort"].(float64) != 0 {
		t.Fatalf("update clobbered unsubmitted fields: %#v", env.Data)
	}
}

func TestUpdateInvalidInput(t *testing.T) {
	api, _ := newAPI(seededRow(7, "连签 7 天", 7, 100, milestonesvc.StatusEnabled))
	r := newRouter(api)

	cases := []string{
		`{}`,                   // empty
		`{"foo":1}`,            // unknown key only
		`{"name":"x","foo":1}`, // unknown key alongside known
		`{"days":0}`,           // days below 1
		`{"points":-1}`,        // points negative
		`{"status":2}`,         // status out of range
		`{"name":123}`,         // name not string
		`{"days":"7"}`,         // days string
		`{"points":1.5}`,       // points non-integer
		`{"name":"` + strings.Repeat("名", 101) + `"}`, // name too long
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPut, "/admin/sign/milestones/7", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
}

func TestUpdateUnknownID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/sign/milestones/99", `{"days":9}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestUpdateInvalidValuePrecedesExistence(t *testing.T) {
	// v11 order: field validation runs before the service existence check, so
	// an unknown id with an invalid field returns 422, not 404.
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/sign/milestones/99", `{"days":0}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, errData(env))
	}
}

func TestUpdateRequiresUpdatePermission(t *testing.T) {
	api, _ := newAPI(seededRow(7, "连签 7 天", 7, 100, milestonesvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/sign/milestones/7", `{"days":9}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- V36679 · DELETE /admin/sign/milestones/:id (delete) ------------------

func TestDeleteSucceeds(t *testing.T) {
	api, store := newAPI(seededRow(7, "连签 7 天", 7, 100, milestonesvc.StatusEnabled))
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/sign/milestones/7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if len(env.Data) != 0 {
		t.Fatalf("delete data = %#v, want empty object", env.Data)
	}
	if _, found, _ := store.Find(context.Background(), 7); found {
		t.Fatalf("milestone 7 still present after delete")
	}
}

func TestDeleteReferencedRejected(t *testing.T) {
	api, store := newAPI(seededRow(7, "连签 7 天", 7, 100, milestonesvc.StatusEnabled))
	store.seedClaim(7)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/sign/milestones/7", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "sign_milestone_in_use" {
		t.Fatalf("status=%d error=%q, want 422 sign_milestone_in_use", w.Code, errData(env))
	}
	if _, found, _ := store.Find(context.Background(), 7); !found {
		t.Fatalf("referenced milestone must not be deleted")
	}
}

func TestDeleteNotFound(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/sign/milestones/99", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestDeleteNonNumericID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/sign/milestones/abc", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestDeleteRequiresDeletePermission(t *testing.T) {
	api, _ := newAPI(seededRow(7, "连签 7 天", 7, 100, milestonesvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/sign/milestones/7", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- error mapping / auth ------------------------------------------------

func TestStorageFailureMapsTo500(t *testing.T) {
	api := NewMilestoneAdminApi(failingService{err: errors.New("store unavailable")}, fakeActor{id: 1, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/sign/milestones", "")
	if w.Code != http.StatusInternalServerError || errData(env) != "internal_error" {
		t.Fatalf("status=%d error=%q, want 500 internal_error", w.Code, errData(env))
	}
}

func TestDefaultDenyWithoutActor(t *testing.T) {
	api := NewMilestoneAdminApi(milestonesvc.NewAdminService(newFakeStore()), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/sign/milestones", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- domain entry --------------------------------------------------------

// TestD18 is the D18 domain entry owned by this package: the HTTP adapter for
// the /admin/sign/milestones route family. It runs the acceptance
// V36525/V36569/V36605/V36638/V36679 from reference/raw/trace.tsv plus the task
// acceptance (referenced delete rejected 422; no-permission denied 403).
func TestD18(t *testing.T) {
	t.Run("V36525_list", func(t *testing.T) {
		t.Run("success_structure_and_order", TestListSuccessStructureAndOrder)
		t.Run("status_filter_and_pagination", TestListStatusFilterAndPagination)
		t.Run("invalid_query_422", TestListInvalidQuery)
		t.Run("requires_read_permission_403", TestListRequiresReadPermission)
		t.Run("unauthenticated_401", TestListUnauthenticated)
	})
	t.Run("V36569_create", func(t *testing.T) {
		t.Run("success_201_defaults", TestCreateSucceedsWithDefaults)
		t.Run("explicit_fields", TestCreateExplicitFields)
		t.Run("invalid_input_422", TestCreateInvalidInput)
		t.Run("requires_create_permission_403", TestCreateRequiresCreatePermission)
	})
	t.Run("V36605_detail", func(t *testing.T) {
		t.Run("success_200", TestDetailSucceeds)
		t.Run("not_found_404", TestDetailNotFound)
		t.Run("non_numeric_id_404", TestDetailNonNumericID)
		t.Run("requires_read_permission_403", TestDetailRequiresReadPermission)
	})
	t.Run("V36638_update", func(t *testing.T) {
		t.Run("partial_preserves_unsubmitted", TestUpdatePartialPreservesUnsubmitted)
		t.Run("invalid_input_422", TestUpdateInvalidInput)
		t.Run("unknown_id_404", TestUpdateUnknownID)
		t.Run("invalid_value_precedes_existence", TestUpdateInvalidValuePrecedesExistence)
		t.Run("requires_update_permission_403", TestUpdateRequiresUpdatePermission)
	})
	t.Run("V36679_delete", func(t *testing.T) {
		t.Run("success_200", TestDeleteSucceeds)
		t.Run("referenced_rejected_422", TestDeleteReferencedRejected)
		t.Run("not_found_404", TestDeleteNotFound)
		t.Run("non_numeric_id_404", TestDeleteNonNumericID)
		t.Run("requires_delete_permission_403", TestDeleteRequiresDeletePermission)
	})
}
