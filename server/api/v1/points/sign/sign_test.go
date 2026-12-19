package sign

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/milestone"
	signsvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/sign"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// todayStr is "today" in the same Y-m-d form the sign service derives from its
// clock (time.Now, server local time). The handler tests drive the real sign
// service over a MemoryStore, so "today" is computed the same way both sides.
func todayStr() string { return time.Now().Format("2006-01-02") }

// stubResolver is a UserResolver double returning a fixed member identity.
type stubResolver struct {
	userID int64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (int64, bool) { return r.userID, r.ok }

// milestoneMemoryStore is a synthetic milestone.Store over in-memory maps,
// mirroring the decision inputs of v11 SignInService::claimMilestone. It backs
// the real milestone.Service in the HTTP tests so the adapter is exercised
// against real eligibility + idempotency logic rather than a fake Claim.
type milestoneMemoryStore struct {
	milestones map[int64]*milestone.Milestone
	claims     map[[2]int64]*milestone.ClaimRecord
	balance    map[int64]int64
	// recorded captures the RecordClaim grant side so tests can assert single
	// grant semantics.
	recorded int
	// grantErr injects a RecordClaim failure (fault injection).
	grantErr error
}

func newMilestoneStore() *milestoneMemoryStore {
	return &milestoneMemoryStore{
		milestones: map[int64]*milestone.Milestone{},
		claims:     map[[2]int64]*milestone.ClaimRecord{},
		balance:    map[int64]int64{},
	}
}

func (s *milestoneMemoryStore) seed(m milestone.Milestone) {
	s.milestones[m.ID] = &m
}

func (s *milestoneMemoryStore) Milestone(_ context.Context, id int64) (*milestone.Milestone, bool, error) {
	m, ok := s.milestones[id]
	if !ok {
		return nil, false, nil
	}
	return m, true, nil
}

func (s *milestoneMemoryStore) Claimed(_ context.Context, userID, milestoneID int64) (*milestone.ClaimRecord, bool, error) {
	r, ok := s.claims[[2]int64{userID, milestoneID}]
	if !ok {
		return nil, false, nil
	}
	return r, true, nil
}

func (s *milestoneMemoryStore) RecordClaim(_ context.Context, userID int64, m *milestone.Milestone) (int64, error) {
	if s.grantErr != nil {
		return 0, s.grantErr
	}
	key := [2]int64{userID, m.ID}
	if _, exists := s.claims[key]; exists {
		return 0, milestone.ErrAlreadyClaimed
	}
	s.claims[key] = &milestone.ClaimRecord{Days: m.Days, Points: m.Points}
	s.balance[userID] += m.Points
	s.recorded++
	return s.balance[userID], nil
}

// seed bundles the two independent stores' inputs. The sign store (MemoryStore)
// drives the checkin/info endpoints and supplies Info().SerialDays for the
// claim streak; the milestone store drives the claim decision. In production
// the integrator wires both to the same GORM DB.
type seed struct {
	uid             int64
	signRows        map[string]int
	signMilestones  []signsvc.Milestone
	claimMilestones []milestone.Milestone
	resolveOk       bool
}

// build constructs a handler over the real sign.Service (MemoryStore) and the
// real milestone.Service (synthetic store), with the member identity resolved
// per resolveOk.
func build(t *testing.T, s seed) (*Api, *signsvc.MemoryStore, *milestoneMemoryStore) {
	t.Helper()
	signStore := signsvc.NewMemoryStore()
	for date, sd := range s.signRows {
		signStore.SeedSign(s.uid, date, sd)
	}
	for _, m := range s.signMilestones {
		signStore.SeedMilestone(m)
	}
	mStore := newMilestoneStore()
	for _, m := range s.claimMilestones {
		mStore.seed(m)
	}
	api := NewApi(
		signsvc.NewService(signStore),
		milestone.NewService(mStore),
		stubResolver{userID: s.uid, ok: s.resolveOk},
	)
	return api, signStore, mStore
}

// signMilestone7 is the standard 7-day milestone, in both the sign-store and
// milestone-store shapes.
func signMilestone7() signsvc.Milestone {
	return signsvc.Milestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100}
}

func claimMilestone7() milestone.Milestone {
	return milestone.Milestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: milestone.StatusEnabled}
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitSignRouter(r.Group("/api"), api)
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

// do drives the real handler through a gin engine and decodes the envelope.
func do(t *testing.T, r *gin.Engine, method, path, body string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	w := doRaw(r, method, path, body, header)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// doRaw drives the real handler without decoding the body (for gin route-miss
// assertions, whose body is plain text).
func doRaw(r *gin.Engine, method, path, body string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func requireOK(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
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
}

func requireError(t *testing.T, w *httptest.ResponseRecorder, env envelope, wantStatus int, wantCode string) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, wantStatus, w.Body.String())
	}
	if env.Status != "error" || env.Error != wantCode {
		t.Fatalf("envelope = %#v, want error/%s", env, wantCode)
	}
	if !hexTraceID.MatchString(env.TraceID) {
		t.Fatalf("trace_id = %q, want 32 lowercase hex", env.TraceID)
	}
}

// TestD18 is the D18 domain entry owned by this package: the frontend daily
// sign-in endpoints (POST /api/sign/checkin, GET /api/sign/info,
// POST /api/sign/milestones/:id/claim). It runs the acceptance V35512 / V35560
// / V35588 from reference/raw/trace.tsv.
func TestD18(t *testing.T) {
	t.Run("V35512", func(t *testing.T) { t.Run("checkin", testV35512Checkin) })
	t.Run("V35560", func(t *testing.T) { t.Run("info", testV35560Info) })
	t.Run("V35588", func(t *testing.T) { t.Run("milestone_claim", testV35588MilestoneClaim) })
}

// testV35512Checkin covers POST /api/sign/checkin: a fresh sign-in writes one
// sign_log row, a same-day repeat is 422 sign_already_signed with a single row,
// and an anonymous request is 401.
func testV35512Checkin(t *testing.T) {
	t.Run("fresh_checkin_writes_one_row", testCheckinFresh)
	t.Run("same_day_repeat_422_single_row", testCheckinSameDayRepeat)
	t.Run("unauthenticated_401", testCheckinUnauthenticated)
}

func testCheckinFresh(t *testing.T) {
	api, store, _ := build(t, seed{uid: 42, resolveOk: true})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CheckinPath, "", nil)
	requireOK(t, w, env)

	var data checkinResponse
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if !data.SignedToday || data.SerialDays != 1 {
		t.Fatalf("data = %+v, want signed_today=true serial_days=1", data)
	}
	if data.SignDate != todayStr() {
		t.Fatalf("sign_date = %q, want today %q", data.SignDate, todayStr())
	}
	if store.SignRowCount() != 1 {
		t.Fatalf("sign_log rows = %d, want 1", store.SignRowCount())
	}
}

func testCheckinSameDayRepeat(t *testing.T) {
	api, store, _ := build(t, seed{uid: 42, resolveOk: true})
	r := newRouter(api)

	w1, env1 := do(t, r, http.MethodPost, CheckinPath, "", nil)
	requireOK(t, w1, env1)

	w2, env2 := do(t, r, http.MethodPost, CheckinPath, "", nil)
	requireError(t, w2, env2, http.StatusUnprocessableEntity, "sign_already_signed")
	if env2.Message != "今天已经签到过了" {
		t.Fatalf("message = %q, want 今天已经签到过了", env2.Message)
	}
	if store.SignRowCount() != 1 {
		t.Fatalf("sign_log rows = %d, want 1 (no second row)", store.SignRowCount())
	}
}

func testCheckinUnauthenticated(t *testing.T) {
	api, store, _ := build(t, seed{uid: 42, resolveOk: false})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CheckinPath, "", nil)
	requireError(t, w, env, http.StatusUnauthorized, "unauthenticated")
	if store.SignRowCount() != 0 {
		t.Fatalf("sign_log rows = %d, want 0 (no write on 401)", store.SignRowCount())
	}
}

// testV35560Info covers GET /api/sign/info: streak / signed dates / milestone
// claim statuses are returned, a query string is 422 validation_failed, and an
// anonymous request is 401.
func testV35560Info(t *testing.T) {
	t.Run("returns_streak_dates_milestones", testInfoReturnsShape)
	t.Run("query_param_422", testInfoQueryParamRejected)
	t.Run("unauthenticated_401", testInfoUnauthenticated)
}

func testInfoReturnsShape(t *testing.T) {
	today := todayStr()
	api, _, _ := build(t, seed{
		uid:      42,
		signRows: map[string]int{today: 3},
		signMilestones: []signsvc.Milestone{
			{ID: 1, Name: "连签 3 天", Days: 3, Points: 30},
			{ID: 2, Name: "连签 7 天", Days: 7, Points: 100},
		},
		resolveOk: true,
	})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, InfoPath, "", nil)
	requireOK(t, w, env)

	var data infoResponse
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if !data.SignedToday {
		t.Fatalf("signed_today = false, want true (signed today)")
	}
	if data.SerialDays != 3 {
		t.Fatalf("serial_days = %d, want 3", data.SerialDays)
	}
	if len(data.SignedDates) != 1 || data.SignedDates[0] != today {
		t.Fatalf("signed_dates = %v, want [%s]", data.SignedDates, today)
	}
	if len(data.Milestones) != 2 {
		t.Fatalf("milestones = %+v, want 2", data.Milestones)
	}
	m1, m2 := data.Milestones[0], data.Milestones[1]
	if m1.ID != 1 || !m1.Achieved || m1.Claimed || !m1.Claimable {
		t.Fatalf("milestone 1 = %+v, want achieved+claimable not claimed", m1)
	}
	if m2.ID != 2 || m2.Achieved || m2.Claimed || m2.Claimable {
		t.Fatalf("milestone 2 = %+v, want not achieved/claimed/claimable", m2)
	}
}

func testInfoQueryParamRejected(t *testing.T) {
	api, _, _ := build(t, seed{uid: 42, resolveOk: true})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, InfoPath+"?foo=1", "", nil)
	requireError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
}

func testInfoUnauthenticated(t *testing.T) {
	api, _, _ := build(t, seed{uid: 42, resolveOk: false})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, InfoPath, "", nil)
	requireError(t, w, env, http.StatusUnauthorized, "unauthenticated")
}

// testV35588MilestoneClaim covers POST /api/sign/milestones/:id/claim: a fresh
// grant, idempotent already_claimed, not-eligible 422, not-found 404, a
// disabled milestone 404, an invalid id (non-`\d+`) 404, id 0 404
// sign_milestone_not_found, and anonymous 401.
func testV35588MilestoneClaim(t *testing.T) {
	t.Run("fresh_grant", testClaimFresh)
	t.Run("fresh_grant_zero_balance_includes_balance_after", testClaimFreshZeroBalance)
	t.Run("already_claimed_idempotent", testClaimAlreadyClaimed)
	t.Run("not_eligible_422", testClaimNotEligible)
	t.Run("not_found_404", testClaimNotFound)
	t.Run("disabled_404", testClaimDisabled)
	t.Run("invalid_id_not_found_404", testClaimInvalidID)
	t.Run("zero_id_sign_milestone_not_found_404", testClaimZeroID)
	t.Run("unauthenticated_401", testClaimUnauthenticated)
}

func claimPath(id string) string { return "/api/sign/milestones/" + id + "/claim" }

// claimSeed builds a claim handler with a streak of serialDays today and the
// given milestone-store milestones.
func claimSeed(t *testing.T, serialDays int, ms []milestone.Milestone, resolveOk bool) (*Api, *signsvc.MemoryStore, *milestoneMemoryStore) {
	t.Helper()
	return build(t, seed{
		uid:             42,
		signRows:        map[string]int{todayStr(): serialDays},
		claimMilestones: ms,
		resolveOk:       resolveOk,
	})
}

func testClaimFresh(t *testing.T) {
	api, _, mStore := claimSeed(t, 7, []milestone.Milestone{claimMilestone7()}, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, claimPath("7"), "", nil)
	requireOK(t, w, env)

	var data claimResponse
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.MilestoneID != 7 || data.Points != 100 || data.AlreadyClaimed {
		t.Fatalf("data = %+v, want milestone 7 / points 100 / not already_claimed", data)
	}
	if data.BalanceAfter == nil || *data.BalanceAfter != 100 {
		t.Fatalf("balance_after = %v, want 100", data.BalanceAfter)
	}
	if mStore.recorded != 1 {
		t.Fatalf("RecordClaim calls = %d, want 1", mStore.recorded)
	}
}

// testClaimFreshZeroBalance pins the v11 contract that a fresh grant always
// carries balance_after, even when the granted balance is 0 (v11 returns
// (int)$result['balance_after'] unconditionally on a fresh grant).
func testClaimFreshZeroBalance(t *testing.T) {
	m := claimMilestone7()
	m.Points = 0
	api, _, mStore := claimSeed(t, 7, []milestone.Milestone{m}, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, claimPath("7"), "", nil)
	requireOK(t, w, env)

	var data claimResponse
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.AlreadyClaimed {
		t.Fatalf("already_claimed = true, want fresh grant")
	}
	if data.BalanceAfter == nil || *data.BalanceAfter != 0 {
		t.Fatalf("balance_after = %v, want present and 0", data.BalanceAfter)
	}
	if mStore.recorded != 1 {
		t.Fatalf("RecordClaim calls = %d, want 1", mStore.recorded)
	}
}

func testClaimAlreadyClaimed(t *testing.T) {
	api, _, mStore := claimSeed(t, 7, []milestone.Milestone{claimMilestone7()}, true)
	r := newRouter(api)

	w1, env1 := do(t, r, http.MethodPost, claimPath("7"), "", nil)
	requireOK(t, w1, env1)

	w2, env2 := do(t, r, http.MethodPost, claimPath("7"), "", nil)
	requireOK(t, w2, env2)
	var data claimResponse
	if err := json.Unmarshal(env2.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env2.Data, err)
	}
	if !data.AlreadyClaimed {
		t.Fatalf("already_claimed = false, want true (idempotent re-claim)")
	}
	if data.Points != 100 {
		t.Fatalf("points = %d, want 100 (original grant)", data.Points)
	}
	// balance_after is omitted from the already_claimed response.
	if data.BalanceAfter != nil {
		t.Fatalf("balance_after = %v, want omitted (already_claimed)", data.BalanceAfter)
	}
	if strings.Contains(string(env2.Data), "balance_after") {
		t.Fatalf("already_claimed response must omit balance_after: %s", env2.Data)
	}
	if mStore.recorded != 1 {
		t.Fatalf("RecordClaim calls = %d, want 1 (no re-grant)", mStore.recorded)
	}
}

func testClaimNotEligible(t *testing.T) {
	api, _, mStore := claimSeed(t, 6, []milestone.Milestone{claimMilestone7()}, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, claimPath("7"), "", nil)
	requireError(t, w, env, http.StatusUnprocessableEntity, "sign_milestone_not_eligible")
	if env.Message != "连续签到天数尚未达到该里程碑要求" {
		t.Fatalf("message = %q, want 连续签到天数尚未达到该里程碑要求", env.Message)
	}
	if mStore.recorded != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0 (no grant on ineligible)", mStore.recorded)
	}
}

func testClaimNotFound(t *testing.T) {
	api, _, mStore := claimSeed(t, 30, nil, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, claimPath("99"), "", nil)
	requireError(t, w, env, http.StatusNotFound, "sign_milestone_not_found")
	if mStore.recorded != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0", mStore.recorded)
	}
}

func testClaimDisabled(t *testing.T) {
	m := claimMilestone7()
	m.Status = milestone.StatusDisabled
	api, _, mStore := claimSeed(t, 30, []milestone.Milestone{m}, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, claimPath("7"), "", nil)
	requireError(t, w, env, http.StatusNotFound, "sign_milestone_not_found")
	if mStore.recorded != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0", mStore.recorded)
	}
}

// testClaimInvalidID pins the v11 route shape `id => '\d+'`: an id outside
// that shape never reaches the controller (framework 404), reproduced here as
// not_found 404 — not validation_failed, and with no service call.
func testClaimInvalidID(t *testing.T) {
	api, _, mStore := claimSeed(t, 30, nil, true)
	r := newRouter(api)

	for _, id := range []string{"abc", "-1", "1.5", "+7", "7x"} {
		w, env := do(t, r, http.MethodPost, claimPath(id), "", nil)
		requireError(t, w, env, http.StatusNotFound, "not_found")
	}
	if mStore.recorded != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0 (no grant on invalid id)", mStore.recorded)
	}
}

// testClaimZeroID pins the v11 controller path for id 0: "0" matches `\d+` and
// reaches the controller, where `WHERE id=0 AND status=1` finds nothing → 404
// sign_milestone_not_found (not not_found, and not validation_failed).
func testClaimZeroID(t *testing.T) {
	api, _, mStore := claimSeed(t, 30, nil, true)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, claimPath("0"), "", nil)
	requireError(t, w, env, http.StatusNotFound, "sign_milestone_not_found")
	if mStore.recorded != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0", mStore.recorded)
	}
}

func testClaimUnauthenticated(t *testing.T) {
	api, _, mStore := claimSeed(t, 30, []milestone.Milestone{claimMilestone7()}, false)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, claimPath("7"), "", nil)
	requireError(t, w, env, http.StatusUnauthorized, "unauthenticated")
	if mStore.recorded != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0 (no grant on 401)", mStore.recorded)
	}
}

// TestClaimUsesInfoStreak pins the wiring: the claim handler derives serialDays
// from the checkin service's Info (v11 claimMilestone reads currentSerialDays)
// and feeds it to milestone.Service.Claim, so a streak below the milestone
// days is ineligible while an equal streak is eligible.
func TestClaimUsesInfoStreak(t *testing.T) {
	api6, _, _ := claimSeed(t, 6, []milestone.Milestone{claimMilestone7()}, true)
	r6 := newRouter(api6)
	w, env := do(t, r6, http.MethodPost, claimPath("7"), "", nil)
	requireError(t, w, env, http.StatusUnprocessableEntity, "sign_milestone_not_eligible")

	api7, _, _ := claimSeed(t, 7, []milestone.Milestone{claimMilestone7()}, true)
	r7 := newRouter(api7)
	w2, env2 := do(t, r7, http.MethodPost, claimPath("7"), "", nil)
	requireOK(t, w2, env2)
	var data claimResponse
	if err := json.Unmarshal(env2.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env2.Data, err)
	}
	if data.AlreadyClaimed || data.MilestoneID != 7 {
		t.Fatalf("data = %+v, want fresh grant for milestone 7", data)
	}
}

// TestCheckinUnauthenticatedNoResolver proves a nil resolver denies every
// request (default deny), exactly like the wired-adapter guarantee.
func TestCheckinUnauthenticatedNoResolver(t *testing.T) {
	signStore := signsvc.NewMemoryStore()
	api := NewApi(signsvc.NewService(signStore), milestone.NewService(newMilestoneStore()), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CheckinPath, "", nil)
	requireError(t, w, env, http.StatusUnauthorized, "unauthenticated")
	if signStore.SignRowCount() != 0 {
		t.Fatalf("sign_log rows = %d, want 0", signStore.SignRowCount())
	}
}

// TestServiceErrorMapsInternalError proves an arbitrary service error maps to
// internal_error 500 without leaking the underlying text.
func TestServiceErrorMapsInternalError(t *testing.T) {
	checkin := &spyCheckin{err: errors.New("boom: secret detail")}
	api := NewApi(checkin, &spyClaim{}, stubResolver{userID: 42, ok: true})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CheckinPath, "", nil)
	requireError(t, w, env, http.StatusInternalServerError, "internal_error")
	if strings.Contains(w.Body.String(), "boom") || strings.Contains(w.Body.String(), "secret detail") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
}

// TestClaimStoreErrorMapsInternalError injects a RecordClaim (milestone store
// atomic grant) failure and asserts the claim endpoint maps it to
// internal_error 500 with no grant and no leaked detail.
func TestClaimStoreErrorMapsInternalError(t *testing.T) {
	api, _, mStore := claimSeed(t, 7, []milestone.Milestone{claimMilestone7()}, true)
	mStore.grantErr = errors.New("ledger down: secret detail")
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, claimPath("7"), "", nil)
	requireError(t, w, env, http.StatusInternalServerError, "internal_error")
	if strings.Contains(w.Body.String(), "secret detail") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
	if mStore.recorded != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0 (failed grant must not record)", mStore.recorded)
	}
}

// spyCheckin / spyClaim are minimal fakes for the adapter-wiring assertions.
type spyCheckin struct {
	result *signsvc.CheckinResult
	info   *signsvc.InfoResult
	err    error
	calls  int
}

func (s *spyCheckin) Checkin(context.Context, int64) (*signsvc.CheckinResult, error) {
	s.calls++
	return s.result, s.err
}

func (s *spyCheckin) Info(context.Context, int64) (*signsvc.InfoResult, error) {
	return s.info, s.err
}

type spyClaim struct {
	result milestone.Result
	err    error
	calls  int
	// lastSerialDays records the serialDays argument of the most recent Claim
	// call so tests can pin the Info().SerialDays wiring.
	lastSerialDays int
}

func (s *spyClaim) Claim(_ context.Context, _ int64, _ int64, serialDays int) (milestone.Result, error) {
	s.calls++
	s.lastSerialDays = serialDays
	return s.result, s.err
}

// TestClaimMilestoneParsesID pins the strict `\d+` id parse: a non-`\d+` id is
// not_found 404 before any service call, and the bare "0" (which matches the
// route shape) flows through to the milestone service as id 0.
func TestClaimMilestoneParsesID(t *testing.T) {
	claim := &spyClaim{result: milestone.Result{MilestoneID: 7, Points: 100}}
	checkin := &spyCheckin{info: &signsvc.InfoResult{SerialDays: 7}}
	api := NewApi(checkin, claim, stubResolver{userID: 42, ok: true})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, claimPath("abc"), "", nil)
	requireError(t, w, env, http.StatusNotFound, "not_found")
	if claim.calls != 0 {
		t.Fatalf("Claim called %d times, want 0 (invalid id must not reach the service)", claim.calls)
	}

	// "0" matches `\d+` and must be forwarded to the service as id 0.
	w2, _ := do(t, r, http.MethodPost, claimPath("0"), "", nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (id 0 forwarded to service)", w2.Code)
	}
	if claim.calls != 1 || claim.lastSerialDays != 7 {
		t.Fatalf("Claim calls=%d lastSerialDays=%d, want 1 call with serialDays 7", claim.calls, claim.lastSerialDays)
	}
}

// TestClaimForwardsInfoStreakToClaim pins the exact wiring: the claim handler
// passes Info().SerialDays as the serialDays argument to milestone.Claim.
func TestClaimForwardsInfoStreakToClaim(t *testing.T) {
	claim := &spyClaim{result: milestone.Result{MilestoneID: 7, Points: 100}}
	checkin := &spyCheckin{info: &signsvc.InfoResult{SerialDays: 5}}
	api := NewApi(checkin, claim, stubResolver{userID: 42, ok: true})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, claimPath("7"), "", nil)
	requireOK(t, w, env)
	if claim.calls != 1 {
		t.Fatalf("Claim called %d times, want 1", claim.calls)
	}
	if claim.lastSerialDays != 5 {
		t.Fatalf("Claim serialDays = %d, want 5 (from Info().SerialDays)", claim.lastSerialDays)
	}
}

// TestNewApiPanicsOnNilService pins the constructor's programming-error guard.
func TestNewApiPanicsOnNilService(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewApi(nil checkin, …) did not panic")
		}
	}()
	_ = NewApi(nil, &spyClaim{}, stubResolver{})
}

// TestNewApiPanicsOnNilClaimService pins the claim-side guard.
func TestNewApiPanicsOnNilClaimService(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewApi(checkin, nil claim, …) did not panic")
		}
	}()
	_ = NewApi(&spyCheckin{}, nil, stubResolver{})
}

// TestInitSignRouterMountsRoutes proves the three routes are mounted: each hits
// the sign handler (401 unauthenticated under a nil resolver, with the v11
// envelope), while a wrong method on a known path is a gin route-miss.
func TestInitSignRouterMountsRoutes(t *testing.T) {
	api := NewApi(signsvc.NewService(signsvc.NewMemoryStore()), milestone.NewService(newMilestoneStore()), nil)
	r := newRouter(api)

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, CheckinPath},
		{http.MethodGet, InfoPath},
		{http.MethodPost, claimPath("7")},
	} {
		w, env := do(t, r, tc.method, tc.path, "", nil)
		if w.Code != http.StatusUnauthorized || env.Status != "error" || env.Error != "unauthenticated" {
			t.Fatalf("%s %s = %d/%#v, want 401 unauthenticated (route mounted)", tc.method, tc.path, w.Code, env)
		}
	}

	// A wrong method on a known path is a gin route-miss (plain-text 404, not
	// a sign envelope).
	w := doRaw(r, http.MethodGet, CheckinPath, "", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("GET /api/sign/checkin status = %d, want 404 (no GET route)", w.Code)
	}
}
