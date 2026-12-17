package records

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	recordread "github.com/flipped-aurora/gin-vue-admin/server/service/member/recordread"
	svcrecords "github.com/flipped-aurora/gin-vue-admin/server/service/member/records"
	recordwrite "github.com/flipped-aurora/gin-vue-admin/server/service/member/recordwrite"
	"github.com/gin-gonic/gin"
)

// fixedNow is a deterministic clock so two consecutive upserts land in the
// same microsecond, forcing the GREATEST(new, touch+1) bump.
var fixedNow = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

// t0 is a fixed base time for seeded read rows.
var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// stubResolver is a UserResolver double returning a fixed member identity.
type stubResolver struct {
	userID uint32
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (uint32, bool) { return r.userID, r.ok }

// newWriteAPI builds a handler backed by a real recordwrite.Service
// (MemoryStore + contract-mode key normalizer + fixed clock) plus a nil read
// service — sufficient for the POST endpoint.
func newWriteAPI(t *testing.T, userID uint32) (*Api, *recordwrite.MemoryStore) {
	t.Helper()
	store := recordwrite.NewMemoryStore()
	svc := recordwrite.New(store, svcrecords.New(nil, nil))
	svc.WithClock(func() time.Time { return fixedNow })
	return NewApi(svc, nil, stubResolver{userID: userID, ok: true}), store
}

// newReadAPI builds a handler backed by a real recordread.Service (MemoryStore).
func newReadAPI(t *testing.T, userID uint32) (*Api, *recordread.MemoryStore) {
	t.Helper()
	store := recordread.NewMemoryStore()
	svc := recordread.New(store)
	return NewApi(nil, svc, stubResolver{userID: userID, ok: true}), store
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), api)
	return r
}

// envelope is the frontend v11-native body for decoding.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

// doJSON drives the real handler through a gin engine.
func doJSON(t *testing.T, r *gin.Engine, method, path, body string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	} else {
		rd = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w, env
}

// seedPlay inserts a type=4 row into the read store with the given shape.
func seedPlay(store *recordread.MemoryStore, id int64, userID uint32, mid uint8, rid uint32, sid uint8, nid uint16, createdAt time.Time) {
	store.Seed(recordread.Row{
		ID: id, UserID: userID, Mid: mid, Type: svcrecords.TypePlay,
		Rid: rid, Sid: sid, Nid: nid, Touch: uint64(id), CreatedAt: createdAt,
	})
}

// TestD08 is the D08 domain acceptance entry owned by this package: the
// frontend member record HTTP endpoints. It runs the acceptance V24330,
// V24442, V24502, V24553, V24611 and V24688 from reference/raw/trace.tsv.
func TestD08(t *testing.T) {
	t.Run("V24330", testV24330Create)
	t.Run("V24442", testV24442List)
	t.Run("V24502", testV24502Clear)
	t.Run("V24553", testV24553ReadChapters)
	t.Run("V24611", testV24611PlayHistoryPreview)
	t.Run("V24688", testV24688Delete)
	t.Run("auth", testAuth)
	t.Run("fault_injection", testFaultInjection)
}

// --- V24330 POST /api/user/records ---

func testV24330Create(t *testing.T) {
	t.Run("success_collect", testCreateSuccessCollect)
	t.Run("same_key_twice_single_row_touch_increment", testCreateSameKeySingleRowTouchIncrement)
	t.Run("position_exceeds_duration_clamped", testCreatePositionClamped)
	t.Run("type_whitelist_1_to_5", testCreateTypeWhitelist)
	t.Run("browse_download_not_wired", testCreateBrowseDownloadNotWired)
	t.Run("required_fields_missing", testCreateRequiredFieldsMissing)
	t.Run("non_integer_rejected", testCreateNonIntegerRejected)
	t.Run("null_value_rejected", testCreateNullValueRejected)
	t.Run("rid_zero_rejected", testCreateRidZeroRejected)
	t.Run("position_omitted_preserves_progress", testCreatePositionOmittedPreservesProgress)
}

func testCreateSuccessCollect(t *testing.T) {
	api, store := newWriteAPI(t, 7)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/user/records", `{"mid":1,"type":2,"rid":10}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	if !hexTraceID.MatchString(env.TraceID) {
		t.Fatalf("trace_id = %q, want 32 lowercase hex", env.TraceID)
	}
	if w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("X-Trace-Id = %q, want %q", w.Header().Get("X-Trace-Id"), env.TraceID)
	}

	var data writeView
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Mid != 1 || data.Type != 2 || data.Rid != 10 || data.Sid != 0 || data.Nid != 0 {
		t.Fatalf("data = %+v, want mid=1 type=2 rid=10 sid=0 nid=0", data)
	}
	if data.Position != 0 || data.Duration != 0 {
		t.Fatalf("collect progress = %d/%d, want 0/0", data.Position, data.Duration)
	}
	if store.Count(7) != 1 {
		t.Fatalf("rows = %d, want 1", store.Count(7))
	}
}

func testCreateSameKeySingleRowTouchIncrement(t *testing.T) {
	api, store := newWriteAPI(t, 7)
	r := newRouter(api)

	body := `{"mid":1,"type":4,"rid":1,"sid":1,"nid":3,"position":10,"duration":100}`
	w1, env1 := doJSON(t, r, http.MethodPost, "/api/user/records", body, nil)
	if w1.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200 (body %s)", w1.Code, w1.Body.String())
	}
	if env1.Status != "ok" {
		t.Fatalf("first status = %q, want ok", env1.Status)
	}

	key := svcrecords.ObjectKey{MID: 1, Type: svcrecords.TypePlay, RID: 1, SID: 1, NID: 3}
	r1, ok1 := store.Get(7, key)
	if !ok1 {
		t.Fatalf("stored row missing after first upsert")
	}

	w2, env2 := doJSON(t, r, http.MethodPost, "/api/user/records", body, nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("second status = %d, want 200 (body %s)", w2.Code, w2.Body.String())
	}
	if env2.Status != "ok" {
		t.Fatalf("second status = %q, want ok", env2.Status)
	}

	if store.Count(7) != 1 {
		t.Fatalf("rows after two same-key upserts = %d, want 1", store.Count(7))
	}
	r2, ok2 := store.Get(7, key)
	if !ok2 {
		t.Fatalf("stored row missing after second upsert")
	}
	if r2.Touch <= r1.Touch {
		t.Fatalf("touch not monotonic: first=%d second=%d", r1.Touch, r2.Touch)
	}
}

func testCreatePositionClamped(t *testing.T) {
	api, store := newWriteAPI(t, 7)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/user/records", `{"mid":1,"type":4,"rid":1,"sid":1,"nid":1,"position":120,"duration":60}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data writeView
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Position != 60 || data.Duration != 60 {
		t.Fatalf("position=%d duration=%d, want position clamped to 60", data.Position, data.Duration)
	}
	if data.Percent != 100 || !data.Finished {
		t.Fatalf("percent=%d finished=%v, want 100/true", data.Percent, data.Finished)
	}
	stored, ok := store.Get(7, svcrecords.ObjectKey{MID: 1, Type: svcrecords.TypePlay, RID: 1, SID: 1, NID: 1})
	if !ok || stored.Position != 60 {
		t.Fatalf("stored position = %d (ok=%v), want 60", stored.Position, ok)
	}
}

func testCreateTypeWhitelist(t *testing.T) {
	api, store := newWriteAPI(t, 7)
	r := newRouter(api)

	for _, typ := range []string{"0", "6", "7", "255"} {
		w, env := doJSON(t, r, http.MethodPost, "/api/user/records", `{"mid":1,"type":`+typ+`,"rid":10}`, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("type=%s status = %d, want 422 (body %s)", typ, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("type=%s envelope = %#v, want error/validation_failed", typ, env)
		}
	}
	if store.Count(7) != 0 {
		t.Fatalf("rows after invalid types = %d, want 0", store.Count(7))
	}
}

func testCreateBrowseDownloadNotWired(t *testing.T) {
	// type=1 (browse) and type=5 (download) are valid v11 types whose write
	// paths (recordBrowse / recordClientDownload) are owned by other slices and
	// not yet in the Go service layer: recordwrite rejects them as not writable
	// by the generic upsert, which surfaces as validation_failed 422.
	api, store := newWriteAPI(t, 7)
	r := newRouter(api)

	for _, typ := range []string{"1", "5"} {
		w, env := doJSON(t, r, http.MethodPost, "/api/user/records", `{"mid":1,"type":`+typ+`,"rid":10}`, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("type=%s status = %d, want 422 (body %s)", typ, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("type=%s envelope = %#v, want error/validation_failed", typ, env)
		}
	}
	if store.Count(7) != 0 {
		t.Fatalf("rows after unwired types = %d, want 0", store.Count(7))
	}
}

func testCreateRequiredFieldsMissing(t *testing.T) {
	api, store := newWriteAPI(t, 7)
	r := newRouter(api)

	for _, body := range []string{
		`{"type":2,"rid":10}`,         // missing mid
		`{"mid":1,"rid":10}`,          // missing type
		`{"mid":1,"type":2}`,          // missing rid
		`{"mid":0,"type":2,"rid":10}`, // mid < 1
	} {
		w, env := doJSON(t, r, http.MethodPost, "/api/user/records", body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (resp %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %q envelope = %#v, want error/validation_failed", body, env)
		}
	}
	if store.Count(7) != 0 {
		t.Fatalf("rows after missing required = %d, want 0", store.Count(7))
	}
}

func testCreateNonIntegerRejected(t *testing.T) {
	api, store := newWriteAPI(t, 7)
	r := newRouter(api)

	for _, body := range []string{
		`{"mid":1,"type":2.5,"rid":10}`,
		`{"mid":1,"type":2,"rid":1.5}`,
		`{"mid":1,"type":2,"rid":10,"position":-1}`,
		`{"mid":1,"type":2,"rid":10,"nid":"01"}`,
		`{"mid":1,"type":2,"rid":10,"sid":"1e3"}`,
	} {
		w, env := doJSON(t, r, http.MethodPost, "/api/user/records", body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (resp %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %q envelope = %#v, want error/validation_failed", body, env)
		}
	}
	if store.Count(7) != 0 {
		t.Fatalf("rows after non-integer = %d, want 0", store.Count(7))
	}
}

func testCreateNullValueRejected(t *testing.T) {
	api, store := newWriteAPI(t, 7)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/user/records", `{"mid":1,"type":2,"rid":null}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if store.Count(7) != 0 {
		t.Fatalf("rows after null = %d, want 0", store.Count(7))
	}
}

func testCreateRidZeroRejected(t *testing.T) {
	api, store := newWriteAPI(t, 7)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/user/records", `{"mid":1,"type":2,"rid":0}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if store.Count(7) != 0 {
		t.Fatalf("rows after rid=0 = %d, want 0", store.Count(7))
	}
}

func testCreatePositionOmittedPreservesProgress(t *testing.T) {
	api, store := newWriteAPI(t, 7)
	r := newRouter(api)
	key := svcrecords.ObjectKey{MID: 1, Type: svcrecords.TypePlay, RID: 1, SID: 1, NID: 1}

	// First write carries progress.
	w1, _ := doJSON(t, r, http.MethodPost, "/api/user/records", `{"mid":1,"type":4,"rid":1,"sid":1,"nid":1,"position":30,"duration":60}`, nil)
	if w1.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200", w1.Code)
	}
	// Second write carries neither position nor duration (video page-load).
	w2, env2 := doJSON(t, r, http.MethodPost, "/api/user/records", `{"mid":1,"type":4,"rid":1,"sid":1,"nid":1}`, nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("second status = %d, want 200 (body %s)", w2.Code, w2.Body.String())
	}
	var data writeView
	if err := json.Unmarshal(env2.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Position != 30 || data.Duration != 60 {
		t.Fatalf("position=%d duration=%d, want preserved 30/60", data.Position, data.Duration)
	}
	stored, ok := store.Get(7, key)
	if !ok || stored.Position != 30 || stored.Duration != 60 {
		t.Fatalf("stored progress = %+v, want 30/60", stored)
	}
}

// --- V24442 GET /api/user/records ---

func testV24442List(t *testing.T) {
	t.Run("paginated_list", testListPaginated)
	t.Run("default_aggregation_excludes_browse_download", testListDefaultAggregation)
	t.Run("explicit_type_filter", testListExplicitType)
	t.Run("unknown_query_key_rejected", testListUnknownKeyRejected)
	t.Run("invalid_type_rejected", testListInvalidType)
}

func testListPaginated(t *testing.T) {
	api, store := newReadAPI(t, 7)
	for i := int64(1); i <= 3; i++ {
		store.Seed(recordread.Row{
			ID: i, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeCollect,
			Rid: uint32(i), CreatedAt: t0.Add(time.Duration(i) * time.Minute),
		})
	}
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/records?type=2&page=1&per_page=2", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}

	var data struct {
		Items      []recordView `json:"items"`
		Pagination struct {
			Page       int   `json:"page"`
			PerPage    int   `json:"per_page"`
			Total      int64 `json:"total"`
			TotalPages int64 `json:"total_pages"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Pagination.Total != 3 || data.Pagination.TotalPages != 2 {
		t.Fatalf("pagination = %+v, want total=3 total_pages=2", data.Pagination)
	}
	if len(data.Items) != 2 {
		t.Fatalf("items = %d, want 2 (per_page=2)", len(data.Items))
	}
	// Newest first: page 1 holds rid 3 and 2.
	if data.Items[0].Rid != 3 || data.Items[1].Rid != 2 {
		t.Fatalf("page rids = %d,%d, want 3,2", data.Items[0].Rid, data.Items[1].Rid)
	}
	if data.Items[0].ID == 0 {
		t.Fatalf("read item id = 0, want a positive id")
	}
}

func testListDefaultAggregation(t *testing.T) {
	api, store := newReadAPI(t, 7)
	store.Seed(recordread.Row{ID: 1, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeBrowse, Rid: 101, CreatedAt: t0})
	store.Seed(recordread.Row{ID: 2, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeCollect, Rid: 102, CreatedAt: t0})
	store.Seed(recordread.Row{ID: 3, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeWant, Rid: 103, CreatedAt: t0})
	store.Seed(recordread.Row{ID: 4, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypePlay, Rid: 104, Sid: 1, Nid: 1, CreatedAt: t0})
	store.Seed(recordread.Row{ID: 5, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeDownload, Rid: 105, CreatedAt: t0})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/records", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var data struct {
		Items []recordView `json:"items"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if len(data.Items) != 3 {
		t.Fatalf("default aggregation items = %d, want 3 (2/3/4 only)", len(data.Items))
	}
	for _, it := range data.Items {
		if it.Type == svcrecords.TypeBrowse || it.Type == svcrecords.TypeDownload {
			t.Fatalf("default aggregation leaked type=%d", it.Type)
		}
	}
}

func testListExplicitType(t *testing.T) {
	api, store := newReadAPI(t, 7)
	store.Seed(recordread.Row{ID: 1, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeDownload, Rid: 105, CreatedAt: t0})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/records?type=5", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data struct {
		Items []recordView `json:"items"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if len(data.Items) != 1 || data.Items[0].Type != svcrecords.TypeDownload {
		t.Fatalf("explicit type=5 items = %+v, want one download row", data.Items)
	}
}

func testListUnknownKeyRejected(t *testing.T) {
	api, _ := newReadAPI(t, 7)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/records?foo=1", "", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
}

func testListInvalidType(t *testing.T) {
	api, _ := newReadAPI(t, 7)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/records?type=6", "", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
}

// --- V24502 DELETE /api/user/records (clear by type) ---

func testV24502Clear(t *testing.T) {
	t.Run("clear_type2_does_not_touch_type4", testClearType2DoesNotTouchType4)
	t.Run("clear_missing_type_rejected", testClearMissingTypeRejected)
	t.Run("clear_unknown_key_rejected", testClearUnknownKeyRejected)
}

func testClearType2DoesNotTouchType4(t *testing.T) {
	api, store := newReadAPI(t, 7)
	store.Seed(recordread.Row{ID: 1, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeCollect, Rid: 101, CreatedAt: t0})
	store.Seed(recordread.Row{ID: 2, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeCollect, Rid: 102, CreatedAt: t0})
	store.Seed(recordread.Row{ID: 3, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypePlay, Rid: 103, Sid: 1, Nid: 1, CreatedAt: t0})
	store.Seed(recordread.Row{ID: 4, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypePlay, Rid: 104, Sid: 1, Nid: 2, CreatedAt: t0})
	r := newRouter(api)

	w, _ := doJSON(t, r, http.MethodDelete, "/api/user/records?type=2", "", nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", w.Code, w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Fatalf("204 body should be empty, got %q", w.Body.String())
	}
	if store.Count() != 2 {
		t.Fatalf("rows after clear(type=2) = %d, want 2 (type=4 untouched)", store.Count())
	}
	for _, id := range []int64{3, 4} {
		if _, ok := store.Get(id); !ok {
			t.Fatalf("type=4 row %d was wrongly cleared", id)
		}
	}
}

func testClearMissingTypeRejected(t *testing.T) {
	api, store := newReadAPI(t, 7)
	store.Seed(recordread.Row{ID: 1, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeCollect, Rid: 101, CreatedAt: t0})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodDelete, "/api/user/records", "", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if store.Count() != 1 {
		t.Fatalf("rows after missing type = %d, want 1 (no clear)", store.Count())
	}
}

func testClearUnknownKeyRejected(t *testing.T) {
	api, _ := newReadAPI(t, 7)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodDelete, "/api/user/records?type=2&foo=1", "", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
}

// --- V24553 GET /api/user/read-chapters ---

func testV24553ReadChapters(t *testing.T) {
	t.Run("chapters_and_last_position", testReadChaptersChaptersAndLast)
	t.Run("art_sid_folds_to_zero", testReadChaptersArtSidFolds)
	t.Run("invalid_target_rejected", testReadChaptersInvalidTarget)
}

func testReadChaptersChaptersAndLast(t *testing.T) {
	api, store := newReadAPI(t, 7)
	// Art pages 1 and 3 read; page 3 read most recently (highest touch among
	// nid>0 rows), page 1 read twice (duplicate nid).
	store.Seed(recordread.Row{ID: 1, UserID: 7, Mid: svcrecords.MIDArt, Type: svcrecords.TypePlay, Rid: 50, Sid: 0, Nid: 1, Touch: 100, CreatedAt: t0})
	store.Seed(recordread.Row{ID: 2, UserID: 7, Mid: svcrecords.MIDArt, Type: svcrecords.TypePlay, Rid: 50, Sid: 0, Nid: 3, Touch: 300, CreatedAt: t0})
	store.Seed(recordread.Row{ID: 3, UserID: 7, Mid: svcrecords.MIDArt, Type: svcrecords.TypePlay, Rid: 50, Sid: 0, Nid: 1, Touch: 200, CreatedAt: t0})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/read-chapters?mid=2&rid=50&sid=0", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data readChaptersView
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Mid != svcrecords.MIDArt || data.Rid != 50 || data.Sid != 0 {
		t.Fatalf("echo = %+v, want mid=2 rid=50 sid=0", data)
	}
	if !equalUint16(data.ReadChapters, []uint16{1, 3}) {
		t.Fatalf("read_chapters = %v, want [1 3]", data.ReadChapters)
	}
	if data.ReadCount != 2 {
		t.Fatalf("read_count = %d, want 2", data.ReadCount)
	}
	if data.LastChapter != 3 {
		t.Fatalf("last_chapter = %d, want 3", data.LastChapter)
	}
	if data.LastReadAt == nil || !strings.HasPrefix(*data.LastReadAt, "2026-01-01") {
		t.Fatalf("last_read_at = %v, want a 2026-01-01 timestamp", data.LastReadAt)
	}
}

func testReadChaptersArtSidFolds(t *testing.T) {
	api, store := newReadAPI(t, 7)
	seedPlay(store, 1, 7, svcrecords.MIDArt, 70, 0, 5, t0)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/read-chapters?mid=2&rid=70&sid=1", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data readChaptersView
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Sid != 0 {
		t.Fatalf("sid = %d, want 0 (art sid folded)", data.Sid)
	}
}

func testReadChaptersInvalidTarget(t *testing.T) {
	api, _ := newReadAPI(t, 7)
	r := newRouter(api)

	for _, q := range []string{"mid=1&rid=50&sid=0", "mid=12&rid=50&sid=0"} {
		w, env := doJSON(t, r, http.MethodGet, "/api/user/read-chapters?"+q, "", nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("%q envelope = %#v, want error/validation_failed", q, env)
		}
	}
}

// --- V24611 GET /api/user/play-history-preview ---

func testV24611PlayHistoryPreview(t *testing.T) {
	t.Run("merges_by_mid_rid_preserves_order", testPlayPreviewMerge)
	t.Run("default_per_page_three", testPlayPreviewDefaultPerPage)
}

func testPlayPreviewMerge(t *testing.T) {
	api, store := newReadAPI(t, 7)
	// Title 6 watched most recently; title 5 watched over three episodes.
	seedPlay(store, 4, 7, svcrecords.MIDVod, 6, 1, 1, t0.Add(10*time.Minute))
	seedPlay(store, 3, 7, svcrecords.MIDVod, 5, 1, 3, t0.Add(3*time.Minute))
	seedPlay(store, 2, 7, svcrecords.MIDVod, 5, 1, 2, t0.Add(2*time.Minute))
	seedPlay(store, 1, 7, svcrecords.MIDVod, 5, 1, 1, t0.Add(1*time.Minute))
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/play-history-preview?page=1&per_page=20", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data struct {
		Items   []playPreviewItem `json:"items"`
		Total   int               `json:"total"`
		Page    int               `json:"page"`
		PerPage int               `json:"per_page"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Total != 2 {
		t.Fatalf("total = %d, want 2 (one row per title)", data.Total)
	}
	if len(data.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(data.Items))
	}
	// Newest title first: title 6 (id=4), then title 5 (latest nid=3, ids 3,2,1).
	first := data.Items[0]
	if first.ID != 4 || first.Rid != 6 || first.Nid != 1 {
		t.Fatalf("first group = (id=%d,rid=%d,nid=%d), want (4,6,1)", first.ID, first.Rid, first.Nid)
	}
	if !equalInt64(first.GroupIDs, []int64{4}) {
		t.Fatalf("first group_ids = %v, want [4]", first.GroupIDs)
	}
	second := data.Items[1]
	if second.ID != 3 || second.Rid != 5 || second.Nid != 3 {
		t.Fatalf("second group = (id=%d,rid=%d,nid=%d), want (3,5,3)", second.ID, second.Rid, second.Nid)
	}
	if !equalInt64(second.GroupIDs, []int64{3, 2, 1}) {
		t.Fatalf("second group_ids = %v, want [3 2 1]", second.GroupIDs)
	}
}

func testPlayPreviewDefaultPerPage(t *testing.T) {
	api, store := newReadAPI(t, 7)
	for i := int64(1); i <= 6; i++ {
		seedPlay(store, i, 7, svcrecords.MIDVod, uint32(100+i), 1, 1, t0.Add(time.Duration(i)*time.Minute))
	}
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/play-history-preview", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data struct {
		Items   []playPreviewItem `json:"items"`
		PerPage int               `json:"per_page"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.PerPage != 3 {
		t.Fatalf("per_page = %d, want default 3", data.PerPage)
	}
	if len(data.Items) != 3 {
		t.Fatalf("items = %d, want 3 (default per_page)", len(data.Items))
	}
}

// --- V24688 DELETE /api/user/records/{id} ---

func testV24688Delete(t *testing.T) {
	t.Run("delete_single", testDeleteSingle)
	t.Run("delete_missing_idempotent_204", testDeleteMissingIdempotent)
	t.Run("delete_other_user_row_untouched", testDeleteOtherUserRow)
}

func testDeleteSingle(t *testing.T) {
	api, store := newReadAPI(t, 7)
	store.Seed(recordread.Row{ID: 1, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeCollect, Rid: 101, CreatedAt: t0})
	r := newRouter(api)

	w, _ := doJSON(t, r, http.MethodDelete, "/api/user/records/1", "", nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", w.Code, w.Body.String())
	}
	if _, ok := store.Get(1); ok {
		t.Fatalf("row 1 still present after delete")
	}
}

func testDeleteMissingIdempotent(t *testing.T) {
	api, store := newReadAPI(t, 7)
	store.Seed(recordread.Row{ID: 1, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeCollect, Rid: 101, CreatedAt: t0})
	r := newRouter(api)

	// Deleting a never-existing id is idempotent (204), not an error — the
	// recordread slice's documented contract (v11 returns 404; see package doc).
	w, _ := doJSON(t, r, http.MethodDelete, "/api/user/records/9999", "", nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", w.Code, w.Body.String())
	}
	if store.Count() != 1 {
		t.Fatalf("rows after missing delete = %d, want 1 (untouched)", store.Count())
	}
}

func testDeleteOtherUserRow(t *testing.T) {
	api, store := newReadAPI(t, 7)
	store.Seed(recordread.Row{ID: 1, UserID: 9, Mid: svcrecords.MIDVod, Type: svcrecords.TypeCollect, Rid: 101, CreatedAt: t0})
	r := newRouter(api)

	w, _ := doJSON(t, r, http.MethodDelete, "/api/user/records/1", "", nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", w.Code)
	}
	if _, ok := store.Get(1); !ok {
		t.Fatalf("another user's row was wrongly deleted")
	}
}

// --- auth ---

func testAuth(t *testing.T) {
	t.Run("guest_401", testGuestUnauthorized)
	t.Run("banned_or_invalid_resolver_401", testResolverFalseUnauthorized)
}

func testGuestUnauthorized(t *testing.T) {
	// nil resolver → default deny → 401 on every endpoint.
	api := NewApi(nil, nil, nil)
	r := newRouter(api)

	paths := []struct{ method, path, body string }{
		{http.MethodPost, "/api/user/records", `{"mid":1,"type":2,"rid":10}`},
		{http.MethodGet, "/api/user/records", ""},
		{http.MethodDelete, "/api/user/records?type=2", ""},
		{http.MethodDelete, "/api/user/records/1", ""},
		{http.MethodGet, "/api/user/read-chapters?mid=2&rid=1&sid=0", ""},
		{http.MethodGet, "/api/user/play-history-preview", ""},
	}
	for _, p := range paths {
		w, env := doJSON(t, r, p.method, p.path, p.body, nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s status = %d, want 401 (body %s)", p.method, p.path, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "unauthenticated" {
			t.Fatalf("%s %s envelope = %#v, want error/unauthenticated", p.method, p.path, env)
		}
	}
}

func testResolverFalseUnauthorized(t *testing.T) {
	// A resolver that reports ok=false (e.g. a banned/pending member) → 401.
	_, rstore := newReadAPI(t, 7)
	rstore.Seed(recordread.Row{ID: 1, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeCollect, Rid: 101, CreatedAt: t0})
	api := NewApi(nil, recordread.New(rstore), stubResolver{userID: 7, ok: false})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/records", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
	if rstore.Count() != 1 {
		t.Fatalf("rows changed by a denied request = %d, want 1", rstore.Count())
	}
}

// --- fault injection ---

func testFaultInjection(t *testing.T) {
	t.Run("read_store_failure_500", testReadStoreFailure)
	t.Run("write_store_failure_500", testWriteStoreFailure)
}

func testReadStoreFailure(t *testing.T) {
	api, store := newReadAPI(t, 7)
	store.Seed(recordread.Row{ID: 1, UserID: 7, Mid: svcrecords.MIDVod, Type: svcrecords.TypeCollect, Rid: 101, CreatedAt: t0})
	store.FailList(errors.New("db down: secret detail"))
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/records", "", nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if strings.Contains(w.Body.String(), "secret detail") || strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
}

func testWriteStoreFailure(t *testing.T) {
	api, store := newWriteAPI(t, 7)
	store.FailUpsert(errors.New("db down: secret detail"))
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/api/user/records", `{"mid":1,"type":2,"rid":10}`, nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if strings.Contains(w.Body.String(), "secret detail") || strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
}

// --- helpers ---

func equalUint16(a, b []uint16) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalInt64(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
