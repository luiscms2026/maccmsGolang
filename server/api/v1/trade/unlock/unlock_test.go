package unlock

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	ledger "github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	unlocksvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/unlock"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ledgerAdapter adapts the real 18-domain ledger.Service to the unlock
// package's Ledger contract, so the HTTP tests exercise real idempotency and
// insufficient-balance semantics rather than a fake.
type ledgerAdapter struct{ svc *ledger.Service }

func (l ledgerAdapter) Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (unlocksvc.LedgerRecord, error) {
	e, err := l.svc.Record(ctx, uid, bizType, idempotencyKey, delta, bizID, remark)
	if err != nil {
		return unlocksvc.LedgerRecord{}, err
	}
	return unlocksvc.LedgerRecord{ID: e.ID, Replayed: e.IdempotentReplay}, nil
}

// stubResolver is a UserResolver double returning a fixed member identity.
type stubResolver struct {
	userID int64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (int64, bool) { return r.userID, r.ok }

// spyService records Unlock invocations for the adapter wiring assertions.
type spyService struct {
	result *unlocksvc.UnlockResult
	err    error
	calls  int
}

func (s *spyService) Unlock(context.Context, int64, string, string, uint32, int, int) (*unlocksvc.UnlockResult, error) {
	s.calls++
	return s.result, s.err
}

// vodRow returns a whole-content vod content row priced at 100 points
// (points_play=50, points_down=70 for the per-episode dimensions).
func vodRow(id uint32) unlocksvc.ContentRowLookup {
	return func(_ context.Context, mid string, targetID uint32) (*unlocksvc.PriceRow, error) {
		if mid != unlocksvc.MidVod || targetID != id {
			return nil, nil
		}
		return &unlocksvc.PriceRow{Points: 100, PointsPlay: 50, PointsDown: 70}, nil
	}
}

// wholeScope is the default scope: nil PointsType falls back to
// DefaultPointsType (vod whole-content), and vod:view never needs a coordinate
// hook.
func wholeScope() *unlocksvc.Service { return unlocksvc.New(nil, nil, nil) }

// seeded builds a handler over a real unlock.UnlockService (MemoryStore + real
// ledger memory store + content row lookup) with one member pre-seeded.
func seeded(t *testing.T, uid int64, points int64, scope *unlocksvc.Service, contentRow unlocksvc.ContentRowLookup) (*UnlockApi, *ledger.MemoryStore, *unlocksvc.MemoryStore) {
	t.Helper()
	lst := ledger.NewMemoryStore()
	lst.SeedUser(uid, points, 0)
	store := unlocksvc.NewMemoryStore()
	svc := unlocksvc.NewUnlockService(scope, contentRow, store, ledgerAdapter{svc: ledger.New(lst, nil, nil)})
	api := NewUnlockApi(svc, stubResolver{userID: uid, ok: true})
	return api, lst, store
}

func newRouter(api *UnlockApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitUnlockRouter(r.Group("/api"), api)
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

// unlockData is the success data payload {unlocked,points,already}.
type unlockData struct {
	Unlocked bool  `json:"unlocked"`
	Points   int64 `json:"points"`
	Already  bool  `json:"already"`
}

// do drives the real handler through a gin engine with a JSON POST body.
func do(t *testing.T, r *gin.Engine, body string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, UnlockPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// TestD09 is the D09 domain entry owned by this package: the frontend
// content-unlock endpoint (POST /api/trade/content/unlock). It runs the
// acceptance V37009 from reference/raw/trace.tsv.
func TestD09(t *testing.T) {
	t.Run("V37009", testD09V37009ContentUnlock)
}

func testD09V37009ContentUnlock(t *testing.T) {
	t.Run("success_charges_and_unlocks", testUnlockSuccess)
	t.Run("already_unlocked_idempotent", testUnlockAlreadyUnlocked)
	t.Run("rejects_extra_key", testUnlockRejectsExtraKey)
	t.Run("rejects_wrong_type", testUnlockRejectsWrongType)
	t.Run("missing_required_field", testUnlockMissingRequiredField)
	t.Run("invalid_mid_or_dimension", testUnlockInvalidMidOrDimension)
	t.Run("id_below_one", testUnlockIDBelowOne)
	t.Run("coordinate_out_of_range", testUnlockCoordinateOutOfRange)
	t.Run("content_not_found_404", testUnlockContentNotFound)
	t.Run("not_chargeable_422", testUnlockNotChargeable)
	t.Run("coordinates_invalid_422", testUnlockCoordinatesInvalid)
	t.Run("insufficient_balance_no_write", testUnlockInsufficientBalance)
	t.Run("unauthenticated_401", testUnlockUnauthenticated)
	t.Run("service_error_maps_internal_error", testUnlockServiceErrorInternal)
	t.Run("trace_id_reuse_and_generate", testUnlockTraceID)
}

func testUnlockSuccess(t *testing.T) {
	api, lst, store := seeded(t, 42, 1000, wholeScope(), vodRow(1))
	r := newRouter(api)

	w, env := do(t, r, `{"mid":"vod","dimension":"view","id":1}`, nil)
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

	var data unlockData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if !data.Unlocked || data.Already || data.Points != 100 {
		t.Fatalf("data = %+v, want {unlocked:true points:100 already:false}", data)
	}

	// Side effects: one -100 content_unlock ledger row, balance 900, and one
	// content_unlock purchase row.
	if p, _, _ := lst.Account(42); p != 900 {
		t.Fatalf("balance = %d, want 900", p)
	}
	rows := lst.Rows()
	if len(rows) != 1 || rows[0].Delta != -100 || rows[0].BizType != unlocksvc.BizContentUnlock || rows[0].BizID != "vod:view:1" {
		t.Fatalf("ledger rows = %+v, want one -100 content_unlock bizID=vod:view:1 row", rows)
	}
	if store.RowCount() != 1 {
		t.Fatalf("content_unlock rows = %d, want 1", store.RowCount())
	}
	if row, ok := store.Find(42, unlocksvc.MidVod, unlocksvc.DimensionView, 1, 0, 0); !ok || row.Points != 100 {
		t.Fatalf("content_unlock row = %+v (ok=%v), want points=100", row, ok)
	}
}

func testUnlockAlreadyUnlocked(t *testing.T) {
	api, lst, store := seeded(t, 42, 1000, wholeScope(), vodRow(1))
	r := newRouter(api)

	body := `{"mid":"vod","dimension":"view","id":1}`
	w1, _ := do(t, r, body, nil)
	if w1.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200 (body %s)", w1.Code, w1.Body.String())
	}

	// Replay: the already-unlocked fast path — no second deduction, no second
	// row, and the idempotent {unlocked:true, points:0, already:true} body.
	w2, env2 := do(t, r, body, nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("replay status = %d, want 200 (body %s)", w2.Code, w2.Body.String())
	}
	var data unlockData
	if err := json.Unmarshal(env2.Data, &data); err != nil {
		t.Fatalf("decode replay data: %v", err)
	}
	if !data.Unlocked || !data.Already || data.Points != 0 {
		t.Fatalf("replay data = %+v, want {unlocked:true points:0 already:true}", data)
	}
	if lst.RowCount() != 1 {
		t.Fatalf("ledger rows = %d after replay, want 1", lst.RowCount())
	}
	if store.RowCount() != 1 {
		t.Fatalf("content_unlock rows = %d after replay, want 1", store.RowCount())
	}
	if p, _, _ := lst.Account(42); p != 900 {
		t.Fatalf("balance = %d after replay, want 900", p)
	}
}

func testUnlockRejectsExtraKey(t *testing.T) {
	api, lst, _ := seeded(t, 42, 1000, wholeScope(), vodRow(1))
	r := newRouter(api)

	w, env := do(t, r, `{"mid":"vod","dimension":"view","id":1,"extra":1}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after extra key, want 0", lst.RowCount())
	}
}

func testUnlockRejectsWrongType(t *testing.T) {
	api, lst, _ := seeded(t, 42, 1000, wholeScope(), vodRow(1))
	r := newRouter(api)

	// id as a string is a JSON type error → validation_failed.
	w, env := do(t, r, `{"mid":"vod","dimension":"view","id":"1"}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after wrong type, want 0", lst.RowCount())
	}
}

func testUnlockMissingRequiredField(t *testing.T) {
	api, lst, _ := seeded(t, 42, 1000, wholeScope(), vodRow(1))
	r := newRouter(api)

	for _, body := range []string{
		`{"dimension":"view","id":1}`,      // missing mid
		`{"mid":"vod","id":1}`,             // missing dimension
		`{"mid":"vod","dimension":"view"}`, // missing id
	} {
		w, env := do(t, r, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %q envelope = %#v, want error/validation_failed", body, env)
		}
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after missing field, want 0", lst.RowCount())
	}
}

func testUnlockInvalidMidOrDimension(t *testing.T) {
	api, lst, _ := seeded(t, 42, 1000, wholeScope(), vodRow(1))
	r := newRouter(api)

	for _, body := range []string{
		`{"mid":"topic","dimension":"view","id":1}`, // unknown mid
		`{"mid":"vod","dimension":"weird","id":1}`,  // unknown dimension
		`{"mid":"","dimension":"view","id":1}`,      // empty mid
		`{"mid":"vod","dimension":"","id":1}`,       // empty dimension
	} {
		w, env := do(t, r, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %q envelope = %#v, want error/validation_failed", body, env)
		}
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after invalid mid/dimension, want 0", lst.RowCount())
	}
}

func testUnlockIDBelowOne(t *testing.T) {
	api, lst, _ := seeded(t, 42, 1000, wholeScope(), vodRow(1))
	r := newRouter(api)

	for _, body := range []string{
		`{"mid":"vod","dimension":"view","id":0}`,
		`{"mid":"vod","dimension":"view","id":-1}`,
	} {
		w, env := do(t, r, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %q envelope = %#v, want error/validation_failed", body, env)
		}
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after id below 1, want 0", lst.RowCount())
	}
}

// testUnlockCoordinateOutOfRange locks the v11 sid/nid column-width bounds
// (content_unlock.sid tinyint unsigned 0..255, nid smallint unsigned
// 0..65535): an out-of-range coordinate is 422 validation_failed with no write.
func testUnlockCoordinateOutOfRange(t *testing.T) {
	api, lst, _ := seeded(t, 42, 1000, wholeScope(), vodRow(1))
	r := newRouter(api)

	for _, body := range []string{
		`{"mid":"vod","dimension":"view","id":1,"sid":256}`,
		`{"mid":"vod","dimension":"view","id":1,"sid":-1}`,
		`{"mid":"vod","dimension":"view","id":1,"nid":65536}`,
		`{"mid":"vod","dimension":"view","id":1,"nid":-1}`,
	} {
		w, env := do(t, r, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %q envelope = %#v, want error/validation_failed", body, env)
		}
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after out-of-range coordinate, want 0", lst.RowCount())
	}
}

func testUnlockContentNotFound(t *testing.T) {
	// id=2 does not exist in the content row lookup → not_found 404.
	api, lst, store := seeded(t, 42, 1000, wholeScope(), vodRow(1))
	r := newRouter(api)

	w, env := do(t, r, `{"mid":"vod","dimension":"view","id":2}`, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "not_found" {
		t.Fatalf("envelope = %#v, want error/not_found", env)
	}
	if lst.RowCount() != 0 || store.RowCount() != 0 {
		t.Fatalf("missing content wrote state: ledger=%d unlock=%d, want 0/0", lst.RowCount(), store.RowCount())
	}
}

func testUnlockNotChargeable(t *testing.T) {
	// A content row priced at 0 points → validation_failed 422.
	zero := func(_ context.Context, mid string, id uint32) (*unlocksvc.PriceRow, error) {
		if mid != unlocksvc.MidVod || id != 1 {
			return nil, nil
		}
		return &unlocksvc.PriceRow{Points: 0}, nil
	}
	api, lst, store := seeded(t, 42, 1000, wholeScope(), zero)
	r := newRouter(api)

	w, env := do(t, r, `{"mid":"vod","dimension":"view","id":1}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if lst.RowCount() != 0 || store.RowCount() != 0 {
		t.Fatalf("not-chargeable wrote state: ledger=%d unlock=%d, want 0/0", lst.RowCount(), store.RowCount())
	}
}

func testUnlockCoordinatesInvalid(t *testing.T) {
	// Per-episode vod:play; the coordinate (1,7) does not exist.
	episodeExists := func(_ context.Context, id uint32, sid, nid int) (bool, error) {
		return id == 1 && sid == 1 && nid == 5, nil // only (1,5) exists
	}
	row := func(_ context.Context, mid string, id uint32) (*unlocksvc.PriceRow, error) {
		if mid != unlocksvc.MidVod || id != 1 {
			return nil, nil
		}
		return &unlocksvc.PriceRow{Points: 100, PointsPlay: 50}, nil
	}
	perEpisode := func(string) bool { return false } // per-episode pricing
	scope := unlocksvc.New(perEpisode, nil, episodeExists)
	api, lst, store := seeded(t, 42, 1000, scope, row)
	r := newRouter(api)

	w, env := do(t, r, `{"mid":"vod","dimension":"play","id":1,"sid":1,"nid":7}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if lst.RowCount() != 0 || store.RowCount() != 0 {
		t.Fatalf("bad coordinates wrote state: ledger=%d unlock=%d, want 0/0", lst.RowCount(), store.RowCount())
	}
}

func testUnlockInsufficientBalance(t *testing.T) {
	api, lst, store := seeded(t, 42, 50, wholeScope(), vodRow(1)) // price is 100
	r := newRouter(api)

	w, env := do(t, r, `{"mid":"vod","dimension":"view","id":1}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "points_insufficient_balance" {
		t.Fatalf("envelope = %#v, want error/points_insufficient_balance", env)
	}
	// No write: balance intact, no ledger row, no content_unlock row.
	if p, _, _ := lst.Account(42); p != 50 {
		t.Fatalf("balance = %d, want 50", p)
	}
	if lst.RowCount() != 0 || store.RowCount() != 0 {
		t.Fatalf("insufficient balance wrote state: ledger=%d unlock=%d, want 0/0", lst.RowCount(), store.RowCount())
	}
}

func testUnlockUnauthenticated(t *testing.T) {
	// nil resolver → default deny → 401 unauthenticated.
	lst := ledger.NewMemoryStore()
	store := unlocksvc.NewMemoryStore()
	svc := unlocksvc.NewUnlockService(wholeScope(), vodRow(1), store, ledgerAdapter{svc: ledger.New(lst, nil, nil)})
	api := NewUnlockApi(svc, nil)
	r := newRouter(api)

	w, env := do(t, r, `{"mid":"vod","dimension":"view","id":1}`, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after unauthenticated, want 0", lst.RowCount())
	}
}

func testUnlockServiceErrorInternal(t *testing.T) {
	spy := &spyService{err: errors.New("boom: secret detail")}
	api := NewUnlockApi(spy, stubResolver{userID: 42, ok: true})
	r := newRouter(api)

	w, env := do(t, r, `{"mid":"vod","dimension":"view","id":1}`, nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if spy.calls != 1 {
		t.Fatalf("service called %d times, want 1", spy.calls)
	}
	if strings.Contains(w.Body.String(), "boom") || strings.Contains(w.Body.String(), "secret detail") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
}

func testUnlockTraceID(t *testing.T) {
	api, _, _ := seeded(t, 42, 1000, wholeScope(), vodRow(1))
	r := newRouter(api)

	valid := strings.Repeat("a", 32)
	w, env := do(t, r, `{"mid":"vod","dimension":"view","id":1}`, map[string]string{"X-Trace-Id": valid})
	if env.TraceID != valid {
		t.Fatalf("trace_id = %q, want reused %q", env.TraceID, valid)
	}
	if w.Header().Get("X-Trace-Id") != valid {
		t.Fatalf("X-Trace-Id = %q, want %q", w.Header().Get("X-Trace-Id"), valid)
	}

	// Invalid (uppercase) request trace id is replaced with a fresh lowercase one.
	w2, env2 := do(t, r, `{"mid":"vod","dimension":"view","id":1}`, map[string]string{"X-Trace-Id": strings.Repeat("A", 32)})
	if env2.TraceID == strings.Repeat("A", 32) {
		t.Fatalf("uppercase trace id must not be reused: %q", env2.TraceID)
	}
	if !hexTraceID.MatchString(env2.TraceID) {
		t.Fatalf("generated trace_id = %q, want 32 lowercase hex", env2.TraceID)
	}
	if w2.Header().Get("X-Trace-Id") != env2.TraceID {
		t.Fatalf("X-Trace-Id = %q, want %q", w2.Header().Get("X-Trace-Id"), env2.TraceID)
	}
}

// TestUnlockCallsOnlyUnlock proves the adapter's only reachable service surface
// is the transactional Unlock method (the Service interface exposes nothing
// else, so the adapter can never reach scope-rules internals).
func TestUnlockCallsOnlyUnlock(t *testing.T) {
	spy := &spyService{result: &unlocksvc.UnlockResult{Unlocked: true, Points: 100, Already: false}}
	api := NewUnlockApi(spy, stubResolver{userID: 42, ok: true})
	r := newRouter(api)

	w, env := do(t, r, `{"mid":"vod","dimension":"view","id":1}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	if spy.calls != 1 {
		t.Fatalf("Unlock called %d times, want exactly 1", spy.calls)
	}
}
