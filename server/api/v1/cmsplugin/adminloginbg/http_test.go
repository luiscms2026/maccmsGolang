package adminloginbg

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	bg "github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/adminloginbg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
	"github.com/gin-gonic/gin"
)

// imageMIMEs is the v11 ImageRecoder::MIME_TO_EXT key set: the only MIME types
// resolveImageAnnex accepts as images.
var imageMIMEs = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/gif":  true,
	"image/webp": true,
}

// fakeAdmin is an in-memory AdminService with the v11 admin semantics: create
// rejects a missing annex (404 annex_not_found) and a non-image MIME (422
// upload_mime_mismatch), a duplicate annex_id (422 validation_failed), and
// show/update/delete reject a missing id (404 not_found). Synthetic-only.
type fakeAdmin struct {
	mu      sync.Mutex
	nextID  int64
	images  map[int64]ImageView
	annexes map[int64]string // annex id -> mime
}

func newFakeAdmin() *fakeAdmin {
	return &fakeAdmin{nextID: 1, images: map[int64]ImageView{}, annexes: map[int64]string{}}
}

func (f *fakeAdmin) addAnnex(id int64, mime string) { f.annexes[id] = mime }

func (f *fakeAdmin) seed(v ImageView) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if v.ID >= f.nextID {
		f.nextID = v.ID + 1
	}
	f.images[v.ID] = v
}

func annexURL(id int64) string { return "http://cdn.test/img/" + strconv.FormatInt(id, 10) + ".jpg" }

func (f *fakeAdmin) ListImages(_ context.Context, page, perPage int) (ImagePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]int64, 0, len(f.images))
	for id := range f.images {
		ids = append(ids, id)
	}
	// v11 list orders sort ASC, id ASC.
	sort.Slice(ids, func(i, j int) bool {
		a, b := f.images[ids[i]], f.images[ids[j]]
		if a.Sort != b.Sort {
			return a.Sort < b.Sort
		}
		return a.ID < b.ID
	})
	total := int64(len(ids))
	start := (page - 1) * perPage
	if start >= len(ids) {
		return ImagePage{Items: []ImageView{}, Total: total}, nil
	}
	end := start + perPage
	if end > len(ids) {
		end = len(ids)
	}
	items := make([]ImageView, 0, end-start)
	for _, id := range ids[start:end] {
		items = append(items, f.images[id])
	}
	return ImagePage{Items: items, Total: total}, nil
}

func (f *fakeAdmin) CreateImage(_ context.Context, annexID int64, copyright string, sort int32, status int8) (ImageView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	mime, ok := f.annexes[annexID]
	if !ok {
		return ImageView{}, ErrAnnexNotFound
	}
	if !imageMIMEs[mime] {
		return ImageView{}, ErrMimeMismatch
	}
	for _, img := range f.images {
		if img.AnnexID == annexID {
			return ImageView{}, ErrValidation
		}
	}
	id := f.nextID
	f.nextID++
	now := "2026-01-01 00:00:00"
	view := ImageView{ID: id, AnnexID: annexID, URL: annexURL(annexID), Copyright: copyright, Sort: sort, Status: status, CreatedAt: now, UpdatedAt: now}
	f.images[id] = view
	return view, nil
}

func (f *fakeAdmin) UpdateImage(_ context.Context, id int64, annexID *int64, copyright *string, sort *int32, status *int8) (ImageView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	img, ok := f.images[id]
	if !ok {
		return ImageView{}, ErrImageNotFound
	}
	if annexID != nil {
		mime, ok := f.annexes[*annexID]
		if !ok {
			return ImageView{}, ErrAnnexNotFound
		}
		if !imageMIMEs[mime] {
			return ImageView{}, ErrMimeMismatch
		}
		for otherID, o := range f.images {
			if otherID != id && o.AnnexID == *annexID {
				return ImageView{}, ErrValidation
			}
		}
		img.AnnexID = *annexID
		img.URL = annexURL(*annexID)
	}
	if copyright != nil {
		img.Copyright = *copyright
	}
	if sort != nil {
		img.Sort = *sort
	}
	if status != nil {
		img.Status = *status
	}
	img.UpdatedAt = "2026-01-02 00:00:00"
	f.images[id] = img
	return img, nil
}

func (f *fakeAdmin) DeleteImage(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.images[id]; !ok {
		return ErrImageNotFound
	}
	delete(f.images, id)
	return nil
}

func (f *fakeAdmin) get(id int64) (ImageView, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.images[id]
	return v, ok
}

// fakeLimiter is an in-memory fixed-window RateLimiter (INCR + first-EXPIRE +
// TTL), with an injectable error to simulate a storage outage.
type fakeLimiter struct {
	mu      sync.Mutex
	counts  map[string]int64
	expires map[string]time.Time
	err     error
}

func newFakeLimiter() *fakeLimiter {
	return &fakeLimiter{counts: map[string]int64{}, expires: map[string]time.Time{}}
}

func (l *fakeLimiter) IncrFixedWindow(_ context.Context, key string, window time.Duration) (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return 0, l.err
	}
	now := time.Now()
	if exp, ok := l.expires[key]; !ok || now.After(exp) {
		l.expires[key] = now.Add(window)
		l.counts[key] = 0
	}
	l.counts[key]++
	return l.counts[key], nil
}

func (l *fakeLimiter) TTL(_ context.Context, key string) (time.Duration, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return 0, l.err
	}
	exp, ok := l.expires[key]
	if !ok {
		return 0, nil
	}
	d := time.Until(exp)
	if d < 0 {
		return 0, nil
	}
	return d, nil
}

// memImageRepo / memAnnex are synthetic capabilities for the public Present
// path (mirroring the service package's test doubles).
type memImageRepo struct{ rows []bg.ImageRow }

func (m *memImageRepo) ListEnabled(context.Context) ([]bg.ImageRow, error) {
	var out []bg.ImageRow
	for _, r := range m.rows {
		if r.Status == 1 {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Sort != out[j].Sort {
			return out[i].Sort < out[j].Sort
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

type memAnnex struct{ urls map[int64]string }

func (m *memAnnex) ResolveURL(_ context.Context, id int64) (string, bool, error) {
	u, ok := m.urls[id]
	return u, ok, nil
}

// newPresent builds a real service/cmsplugin/adminloginbg.Service over the
// given capabilities, proving the public endpoint reuses Present unchanged.
func newPresent(status bg.StatusProvider, config bg.ConfigProvider, repo bg.ImageRepo, annex bg.AnnexResolver) PresentService {
	return bg.New(status, config, repo, annex)
}

// ---- routers ----

func newAdminRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAdminRouter(r.Group("/admin"), api)
	return r
}

func newPublicRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitPublicRouter(r.Group("/api"), api)
	return r
}

type gvaEnv struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

type statusEnv struct {
	Status  string         `json:"status"`
	Error   string         `json:"error"`
	Message string         `json:"message"`
	TraceID string         `json:"trace_id"`
	Data    map[string]any `json:"data"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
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
	return w
}

func decodeGVA(t *testing.T, w *httptest.ResponseRecorder) gvaEnv {
	t.Helper()
	var env gvaEnv
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode GVA response %q: %v", w.Body.String(), err)
	}
	return env
}

func decodeStatus(t *testing.T, w *httptest.ResponseRecorder) statusEnv {
	t.Helper()
	var env statusEnv
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode status response %q: %v", w.Body.String(), err)
	}
	return env
}

func gvaErr(env gvaEnv) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

// disabledPresent is a PresentService used only to satisfy NewApi for the admin
// tests; it returns an empty result and is never called by admin endpoints.
func disabledPresent() PresentService {
	return newPresent(
		func() (lifecycle.Status, error) { return lifecycle.StatusNotInstalled, nil },
		nil, nil, nil,
	)
}

// ---- admin authorization (negative: no permission, no side effect) ----

func TestListImagesForbiddenWithoutPoint(t *testing.T) {
	api := NewApi(newFakeAdmin(), disabledPresent(), nil, nil, nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodGet, "/admin/admin-login-bg-images", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without authorizer, got %d", w.Code)
	}
	if env := decodeGVA(t, w); env.Code != 7 || gvaErr(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestCreateImageForbiddenWithoutUpdatePoint(t *testing.T) {
	f := newFakeAdmin()
	f.addAnnex(10, "image/png")
	// plugin.read does not authorize the write endpoint.
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointRead), nil, nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/admin-login-bg-images", `{"annex_id":10}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without plugin.update, got %d (body %s)", w.Code, w.Body.String())
	}
	if _, ok := f.get(1); ok {
		t.Fatalf("forbidden create must not write a row")
	}
}

// TestAdminEndpointsAllRequirePoint asserts every admin endpoint is gated by
// its permission point: a request with the wrong point is 403 forbidden and
// never reaches the service (no side effect).
func TestAdminEndpointsAllRequirePoint(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		auth   Authorizer
	}{
		{"list read", http.MethodGet, "/admin/admin-login-bg-images", "", NewPointAuthorizer(PointUpdate)},
		{"create write", http.MethodPost, "/admin/admin-login-bg-images", `{"annex_id":10}`, NewPointAuthorizer(PointRead)},
		{"update write", http.MethodPut, "/admin/admin-login-bg-images/1", `{"copyright":"x"}`, NewPointAuthorizer(PointRead)},
		{"delete write", http.MethodDelete, "/admin/admin-login-bg-images/1", "", NewPointAuthorizer(PointRead)},
	}
	for _, tc := range cases {
		f := newFakeAdmin()
		f.addAnnex(10, "image/png")
		api := NewApi(f, disabledPresent(), tc.auth, nil, nil)
		r := newAdminRouter(api)
		w := do(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d (body %s)", tc.name, w.Code, w.Body.String())
		}
		if gvaErr(decodeGVA(t, w)) != "forbidden" {
			t.Fatalf("%s: expected forbidden envelope, got %#v", tc.name, decodeGVA(t, w))
		}
		if len(f.images) != 0 {
			t.Fatalf("%s: forbidden request must not mutate the store", tc.name)
		}
	}
}

// ---- V48165 GET /admin/admin-login-bg-images ----

func TestListImagesPaginated(t *testing.T) {
	f := newFakeAdmin()
	f.addAnnex(10, "image/png")
	f.addAnnex(11, "image/jpeg")
	f.seed(ImageView{ID: 1, AnnexID: 10, URL: annexURL(10), Copyright: "a", Sort: 5, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	f.seed(ImageView{ID: 2, AnnexID: 11, URL: annexURL(11), Copyright: "b", Sort: 1, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointRead), nil, nil)
	r := newAdminRouter(api)

	w := do(t, r, http.MethodGet, "/admin/admin-login-bg-images", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("expected 2 items, got %#v", env.Data["items"])
	}
	// ordered sort ASC, id ASC: id=2 (sort 1) then id=1 (sort 5)
	if items[0].(map[string]any)["id"] != float64(2) || items[1].(map[string]any)["id"] != float64(1) {
		t.Fatalf("unexpected order: %#v", items)
	}
	pag, _ := env.Data["pagination"].(map[string]any)
	if pag["total"] != float64(2) || pag["page"] != float64(1) || pag["per_page"] != float64(20) || pag["total_pages"] != float64(1) {
		t.Fatalf("pagination = %#v", pag)
	}
}

func TestListImagesRejectsBadPagination(t *testing.T) {
	api := NewApi(newFakeAdmin(), disabledPresent(), NewPointAuthorizer(PointRead), nil, nil)
	r := newAdminRouter(api)
	for _, q := range []string{"?page=0", "?page=-1", "?page=1000000001", "?per_page=0", "?per_page=101", "?per_page=x"} {
		w := do(t, r, http.MethodGet, "/admin/admin-login-bg-images"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q: expected 422, got %d", q, w.Code)
		}
		if gvaErr(decodeGVA(t, w)) != "validation_failed" {
			t.Fatalf("query %q: expected validation_failed, got %#v", q, decodeGVA(t, w))
		}
	}
}

// ---- V48208 POST /admin/admin-login-bg-images ----

func TestCreateImageSuccess(t *testing.T) {
	f := newFakeAdmin()
	f.addAnnex(10, "image/png")
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/admin-login-bg-images", `{"annex_id":10,"copyright":"推广","sort":3,"status":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	if env.Data["id"] != float64(1) || env.Data["annex_id"] != float64(10) || env.Data["copyright"] != "推广" ||
		env.Data["sort"] != float64(3) || env.Data["status"] != float64(1) {
		t.Fatalf("created image = %#v", env.Data)
	}
	if env.Data["url"] != annexURL(10) {
		t.Fatalf("created url = %#v, want %s", env.Data["url"], annexURL(10))
	}
}

func TestCreateImageDefaults(t *testing.T) {
	f := newFakeAdmin()
	f.addAnnex(10, "image/png")
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/admin-login-bg-images", `{"annex_id":10}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Data["copyright"] != "" || env.Data["sort"] != float64(0) || env.Data["status"] != float64(1) {
		t.Fatalf("defaults = %#v, want copyright '', sort 0, status 1", env.Data)
	}
}

func TestCreateImageAnnexNotFound404(t *testing.T) {
	f := newFakeAdmin()
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/admin-login-bg-images", `{"annex_id":999}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d (body %s)", w.Code, w.Body.String())
	}
	if gvaErr(decodeGVA(t, w)) != "annex_not_found" {
		t.Fatalf("expected annex_not_found, got %#v", decodeGVA(t, w))
	}
	if len(f.images) != 0 {
		t.Fatalf("annex_not_found must not write a row")
	}
}

func TestCreateImageNonImageMime422(t *testing.T) {
	f := newFakeAdmin()
	f.addAnnex(20, "text/plain")
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/admin-login-bg-images", `{"annex_id":20}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d (body %s)", w.Code, w.Body.String())
	}
	if gvaErr(decodeGVA(t, w)) != "upload_mime_mismatch" {
		t.Fatalf("expected upload_mime_mismatch, got %#v", decodeGVA(t, w))
	}
}

func TestCreateImageDuplicateAnnex422(t *testing.T) {
	f := newFakeAdmin()
	f.addAnnex(10, "image/png")
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)
	body := `{"annex_id":10}`
	if w := do(t, r, http.MethodPost, "/admin/admin-login-bg-images", body); w.Code != http.StatusOK {
		t.Fatalf("first create: expected 200, got %d", w.Code)
	}
	w := do(t, r, http.MethodPost, "/admin/admin-login-bg-images", body)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("duplicate create: expected 422, got %d", w.Code)
	}
	if gvaErr(decodeGVA(t, w)) != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", decodeGVA(t, w))
	}
}

func TestCreateImageValidation422(t *testing.T) {
	f := newFakeAdmin()
	f.addAnnex(10, "image/png")
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)
	for _, body := range []string{
		`{}`,                                    // annex_id required
		`{"annex_id":0}`,                        // not positive
		`{"annex_id":-1}`,                       // negative
		`{"annex_id":"01"}`,                     // leading zero
		`{"annex_id":1.5}`,                      // fraction
		`{"annex_id":10,"extra":1}`,             // unknown key
		`{"annex_id":10,"copyright":null}`,      // null value
		`{"annex_id":10,"sort":1.5}`,            // sort fraction
		`{"annex_id":10,"status":2}`,            // status enum
		`{"annex_id":10,"copyright":"x\u0000"}`, // control char
		`not-a-json`,
	} {
		w := do(t, r, http.MethodPost, "/admin/admin-login-bg-images", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		if gvaErr(decodeGVA(t, w)) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, decodeGVA(t, w))
		}
	}
	if len(f.images) != 0 {
		t.Fatalf("invalid creates must not write rows")
	}
}

// ---- V48257 PUT /admin/admin-login-bg-images/:id ----

func TestUpdateImageSuccess(t *testing.T) {
	f := newFakeAdmin()
	f.addAnnex(10, "image/png")
	f.addAnnex(11, "image/jpeg")
	f.seed(ImageView{ID: 7, AnnexID: 10, URL: annexURL(10), Copyright: "a", Sort: 1, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)

	w := do(t, r, http.MethodPut, "/admin/admin-login-bg-images/7", `{"copyright":"b","sort":9,"status":0,"annex_id":11}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Data["copyright"] != "b" || env.Data["sort"] != float64(9) || env.Data["status"] != float64(0) || env.Data["annex_id"] != float64(11) {
		t.Fatalf("updated image = %#v", env.Data)
	}
}

func TestUpdateImageNotFound404(t *testing.T) {
	f := newFakeAdmin()
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPut, "/admin/admin-login-bg-images/999", `{"copyright":"x"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d (body %s)", w.Code, w.Body.String())
	}
	if gvaErr(decodeGVA(t, w)) != "not_found" {
		t.Fatalf("expected not_found, got %#v", decodeGVA(t, w))
	}
}

func TestUpdateImageAnnexValidation(t *testing.T) {
	f := newFakeAdmin()
	f.addAnnex(10, "image/png")
	f.addAnnex(20, "text/plain")
	f.seed(ImageView{ID: 7, AnnexID: 10, URL: annexURL(10), Copyright: "a", Sort: 1, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)

	w := do(t, r, http.MethodPut, "/admin/admin-login-bg-images/7", `{"annex_id":999}`)
	if w.Code != http.StatusNotFound || gvaErr(decodeGVA(t, w)) != "annex_not_found" {
		t.Fatalf("annex 999: expected 404 annex_not_found, got %d %#v", w.Code, decodeGVA(t, w))
	}
	w = do(t, r, http.MethodPut, "/admin/admin-login-bg-images/7", `{"annex_id":20}`)
	if w.Code != http.StatusUnprocessableEntity || gvaErr(decodeGVA(t, w)) != "upload_mime_mismatch" {
		t.Fatalf("annex 20: expected 422 upload_mime_mismatch, got %d %#v", w.Code, decodeGVA(t, w))
	}
	// no side effect: annex_id unchanged after both rejections
	got, _ := f.get(7)
	if got.AnnexID != 10 {
		t.Fatalf("rejected updates must not change annex_id: %#v", got)
	}
}

func TestUpdateImageValidation422(t *testing.T) {
	f := newFakeAdmin()
	f.addAnnex(10, "image/png")
	f.seed(ImageView{ID: 7, AnnexID: 10, URL: annexURL(10), Copyright: "a", Sort: 1, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)
	for _, body := range []string{
		`{"extra":1}`,
		`{"copyright":null}`,
		`{"annex_id":0}`,
		`{"sort":1.5}`,
		`{"status":5}`,
	} {
		w := do(t, r, http.MethodPut, "/admin/admin-login-bg-images/7", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		if gvaErr(decodeGVA(t, w)) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, decodeGVA(t, w))
		}
	}
}

func TestUpdateImageInvalidID422(t *testing.T) {
	api := NewApi(newFakeAdmin(), disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPut, "/admin/admin-login-bg-images/abc", `{"copyright":"x"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", w.Code)
	}
	if gvaErr(decodeGVA(t, w)) != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", decodeGVA(t, w))
	}
}

// ---- V48302 DELETE /admin/admin-login-bg-images/:id ----

func TestDeleteImage(t *testing.T) {
	f := newFakeAdmin()
	f.addAnnex(10, "image/png")
	f.seed(ImageView{ID: 7, AnnexID: 10, URL: annexURL(10), Copyright: "a", Sort: 1, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	api := NewApi(f, disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)

	w := do(t, r, http.MethodDelete, "/admin/admin-login-bg-images/7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if _, ok := f.get(7); ok {
		t.Fatalf("image must be deleted")
	}
	w = do(t, r, http.MethodDelete, "/admin/admin-login-bg-images/7", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("second delete: expected 404, got %d", w.Code)
	}
	if gvaErr(decodeGVA(t, w)) != "not_found" {
		t.Fatalf("expected not_found, got %#v", decodeGVA(t, w))
	}
}

func TestDeleteImageInvalidID422(t *testing.T) {
	api := NewApi(newFakeAdmin(), disabledPresent(), NewPointAuthorizer(PointUpdate), nil, nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodDelete, "/admin/admin-login-bg-images/0", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", w.Code)
	}
	if gvaErr(decodeGVA(t, w)) != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", decodeGVA(t, w))
	}
}

// ---- V48415 GET /api/admin-login-bg ----

func TestShowPublicReturnsImages(t *testing.T) {
	svc := newPresent(
		func() (lifecycle.Status, error) { return lifecycle.StatusEnabled, nil },
		func() bg.Config { return bg.Config{Source: bg.SourceUpload, Mode: bg.ModeCarousel} },
		&memImageRepo{rows: []bg.ImageRow{
			{ID: 1, AnnexID: 10, Status: 1, Copyright: "c1", Sort: 1},
			{ID: 2, AnnexID: 11, Status: 1, Copyright: "c2", Sort: 2},
		}},
		&memAnnex{urls: map[int64]string{10: "http://cdn.test/10.jpg", 11: "http://cdn.test/11.jpg"}},
	)
	api := NewApi(newFakeAdmin(), svc, nil, newFakeLimiter(), nil)
	r := newPublicRouter(api)

	w := do(t, r, http.MethodGet, "/api/admin-login-bg", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeStatus(t, w)
	if env.Status != "ok" || env.TraceID == "" {
		t.Fatalf("expected ok envelope with trace_id, got %#v", env)
	}
	data, _ := env.Data["images"].([]any)
	if len(data) != 2 {
		t.Fatalf("expected 2 images, got %#v", env.Data["images"])
	}
	if data[0].(map[string]any)["copyright"] != "c1" {
		t.Fatalf("unexpected first image %#v", data[0])
	}
}

func TestShowPublicDisabledPluginEmpty(t *testing.T) {
	svc := newPresent(
		func() (lifecycle.Status, error) { return lifecycle.StatusNotInstalled, nil },
		nil,
		&memImageRepo{rows: []bg.ImageRow{{ID: 1, AnnexID: 10, Status: 1, Copyright: "c"}}},
		&memAnnex{urls: map[int64]string{10: "http://cdn.test/10.jpg"}},
	)
	api := NewApi(newFakeAdmin(), svc, nil, newFakeLimiter(), nil)
	r := newPublicRouter(api)

	w := do(t, r, http.MethodGet, "/api/admin-login-bg", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeStatus(t, w)
	data, _ := env.Data["images"].([]any)
	if data == nil || len(data) != 0 {
		t.Fatalf("disabled plugin must yield empty images, got %#v", env.Data["images"])
	}
}

func TestShowPublicDanglingAnnexSkipped(t *testing.T) {
	svc := newPresent(
		func() (lifecycle.Status, error) { return lifecycle.StatusEnabled, nil },
		func() bg.Config { return bg.Config{Source: bg.SourceUpload, Mode: bg.ModeCarousel} },
		&memImageRepo{rows: []bg.ImageRow{
			{ID: 1, AnnexID: 10, Status: 1, Copyright: "present", Sort: 1},
			{ID: 2, AnnexID: 99, Status: 1, Copyright: "dangling", Sort: 2},
		}},
		&memAnnex{urls: map[int64]string{10: "http://cdn.test/10.jpg"}}, // 99 missing
	)
	api := NewApi(newFakeAdmin(), svc, nil, newFakeLimiter(), nil)
	r := newPublicRouter(api)

	w := do(t, r, http.MethodGet, "/api/admin-login-bg", "")
	if w.Code != http.StatusOK {
		t.Fatalf("dangling annex must not 500: got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeStatus(t, w)
	data, _ := env.Data["images"].([]any)
	if len(data) != 1 || data[0].(map[string]any)["copyright"] != "present" {
		t.Fatalf("expected only the resolvable image, got %#v", env.Data["images"])
	}
}

func TestShowPublicRateLimited429(t *testing.T) {
	svc := newPresent(
		func() (lifecycle.Status, error) { return lifecycle.StatusEnabled, nil },
		func() bg.Config { return bg.Config{Source: bg.SourceWallpaper, Mode: bg.ModeRandom} },
		nil, nil,
	)
	api := NewApi(newFakeAdmin(), svc, nil, newFakeLimiter(), nil)
	r := newPublicRouter(api)

	// The first rateLimitMax requests are within the window.
	for i := 0; i < rateLimitMax; i++ {
		w := do(t, r, http.MethodGet, "/api/admin-login-bg", "")
		if w.Code != http.StatusOK {
			t.Fatalf("request %d: expected 200, got %d", i+1, w.Code)
		}
	}
	// The next one exceeds the window.
	w := do(t, r, http.MethodGet, "/api/admin-login-bg", "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeStatus(t, w)
	if env.Status != "error" || env.Error != "too_many_requests" {
		t.Fatalf("expected too_many_requests envelope, got %#v", env)
	}
	ra := w.Header().Get("Retry-After")
	n, err := strconv.Atoi(ra)
	if err != nil || n < 1 {
		t.Fatalf("expected Retry-After >= 1, got %q", ra)
	}
}

func TestShowPublicRateLimitFailClosed(t *testing.T) {
	svc := newPresent(
		func() (lifecycle.Status, error) { return lifecycle.StatusEnabled, nil },
		nil, nil, nil,
	)
	lim := newFakeLimiter()
	lim.err = errors.New("valkey down")
	api := NewApi(newFakeAdmin(), svc, nil, lim, nil)
	r := newPublicRouter(api)

	w := do(t, r, http.MethodGet, "/api/admin-login-bg", "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("storage outage must fail-closed as 429, got %d", w.Code)
	}
	if decodeStatus(t, w).Error != "too_many_requests" {
		t.Fatalf("expected too_many_requests, got %#v", decodeStatus(t, w))
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header")
	}
}

func TestShowPublicNilLimiterFailClosed(t *testing.T) {
	svc := newPresent(
		func() (lifecycle.Status, error) { return lifecycle.StatusEnabled, nil },
		nil, nil, nil,
	)
	api := NewApi(newFakeAdmin(), svc, nil, nil, nil)
	r := newPublicRouter(api)
	w := do(t, r, http.MethodGet, "/api/admin-login-bg", "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("nil limiter must fail-closed as 429, got %d", w.Code)
	}
}

func TestShowPublicPresentError500(t *testing.T) {
	// A status-provider error (e.g. db down) surfaces as 500 internal_error
	// with no internal detail leaked.
	svc := newPresent(
		func() (lifecycle.Status, error) { return 0, errors.New("db down") },
		nil, nil, nil,
	)
	api := NewApi(newFakeAdmin(), svc, nil, newFakeLimiter(), nil)
	r := newPublicRouter(api)
	w := do(t, r, http.MethodGet, "/api/admin-login-bg", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", w.Code)
	}
	env := decodeStatus(t, w)
	if env.Error != "internal_error" || env.Message == "db down" {
		t.Fatalf("internal detail must not leak: %#v", env)
	}
}

// ---- helpers ----

func TestRateLimitBucket(t *testing.T) {
	cases := []struct{ in, want string }{
		{"1.2.3.4", "1.2.3.4"},
		{"::ffff:1.2.3.4", "1.2.3.4"},
		{"2001:db8::1", "20010db800000000::/64"},
		{"not-an-ip", "not-an-ip"},
	}
	for _, tc := range cases {
		if got := rateLimitBucket(tc.in); got != tc.want {
			t.Fatalf("rateLimitBucket(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPointAuthorizerWildcard(t *testing.T) {
	a := NewPointAuthorizer("*")
	if !a.Authorize(nil, ActionRead) || !a.Authorize(nil, ActionUpdate) {
		t.Fatal("wildcard must authorize read and update")
	}
	var nilA *PointAuthorizer
	if nilA.Authorize(nil, ActionRead) {
		t.Fatal("nil authorizer must deny")
	}
}
