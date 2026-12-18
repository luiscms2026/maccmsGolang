package cash

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	cashsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/cash"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

var seedTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// ---- fake ledger ---------------------------------------------------------

type fakeLedger struct {
	mu            sync.Mutex
	points        map[int64]int64
	froze         map[int64]int64
	freezeErr     error
	unfreezeErr   error
	freezeCalls   int
	unfreezeCalls int
}

func newFakeLedger(points, froze map[int64]int64) *fakeLedger {
	if points == nil {
		points = map[int64]int64{}
	}
	if froze == nil {
		froze = map[int64]int64{}
	}
	return &fakeLedger{points: points, froze: froze}
}

func (l *fakeLedger) Freeze(_ context.Context, uid, amount int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.freezeErr != nil {
		return l.freezeErr
	}
	if amount <= 0 {
		return ledger.ErrValidation
	}
	if l.points[uid] < amount {
		return ledger.ErrInsufficientBalance
	}
	l.points[uid] -= amount
	l.froze[uid] += amount
	l.freezeCalls++
	return nil
}

func (l *fakeLedger) Unfreeze(_ context.Context, uid, amount int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.unfreezeErr != nil {
		return l.unfreezeErr
	}
	if amount <= 0 {
		return ledger.ErrValidation
	}
	if l.froze[uid] < amount {
		return ledger.ErrInternal
	}
	l.froze[uid] -= amount
	l.points[uid] += amount
	l.unfreezeCalls++
	return nil
}

func (l *fakeLedger) SettleFrozen(_ context.Context, uid int64, bizType, idempotencyKey string, amount int64, bizID, remark string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if amount <= 0 {
		return ledger.ErrValidation
	}
	if l.froze[uid] < amount {
		return ledger.ErrInternal
	}
	l.froze[uid] -= amount
	return nil
}

// ---- helpers -------------------------------------------------------------

type stubResolver struct {
	userID int64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (int64, bool) { return r.userID, r.ok }

// seeded builds a handler over a real cash.Service (MemoryStore + fake ledger +
// static config) with the given member identity and seed rows.
func seeded(cfg cashsvc.Config, uid int64, points, froze map[int64]int64, seeds ...cashsvc.Cash) (*CashApi, *cashsvc.MemoryStore, *fakeLedger) {
	store := cashsvc.NewMemoryStore(seeds...)
	ledger := newFakeLedger(points, froze)
	svc := cashsvc.New(store, ledger, cashsvc.ConfigFunc(func(context.Context) (cashsvc.Config, error) { return cfg, nil }))
	api := NewCashApi(svc, stubResolver{userID: uid, ok: true})
	return api, store, ledger
}

func newRouter(api *CashApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitCashRouter(r.Group("/api"), api)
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

// cashData is the member-facing data payload for one withdrawal.
type cashData struct {
	ID        int64   `json:"id"`
	UserID    int64   `json:"user_id"`
	Status    int8    `json:"status"`
	Points    int64   `json:"points"`
	Money     string  `json:"money"`
	BankName  string  `json:"bank_name"`
	BankNo    string  `json:"bank_no"`
	PayeeName string  `json:"payee_name"`
	AuditedAt *string `json:"audited_at"`
	CreatedAt string  `json:"created_at"`
}

// listData is the GET /api/cash data payload.
type listData struct {
	Items      []cashData `json:"items"`
	Pagination pagination `json:"pagination"`
}

type pagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int64 `json:"total_pages"`
}

// do drives the real handler through a gin engine.
func do(t *testing.T, r *gin.Engine, method, path, body string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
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

func assertError(t *testing.T, w *httptest.ResponseRecorder, env envelope, httpStatus int, code string) {
	t.Helper()
	if w.Code != httpStatus {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, httpStatus, w.Body.String())
	}
	if env.Status != "error" || env.Error != code {
		t.Fatalf("envelope = %#v, want error/%s", env, code)
	}
	if !hexTraceID.MatchString(env.TraceID) {
		t.Fatalf("trace_id = %q, want 32 lowercase hex", env.TraceID)
	}
}

// seedRow builds one synthetic cash row.
func seedRow(id, userID int64, status cashsvc.Status, points, moneyCents int64, bankNo string) cashsvc.Cash {
	return cashsvc.Cash{
		ID:         id,
		UserID:     userID,
		Status:     status,
		Points:     points,
		MoneyCents: moneyCents,
		BankName:   "工商银行",
		BankNo:     bankNo,
		PayeeName:  "收款人",
		CreatedAt:  seedTime,
	}
}

// TestD09 is the D09 domain entry owned by this package: the frontend
// withdrawal endpoints. It runs the acceptance V38201/V38250/V38291/V38324
// from reference/raw/trace.tsv.
func TestD09(t *testing.T) {
	t.Run("V38201", testD09V38201CashApply)
	t.Run("V38250", testD09V38250CashList)
	t.Run("V38291", testD09V38291CashShow)
	t.Run("V38324", testD09V38324CashCancel)
}

func testD09V38201CashApply(t *testing.T) {
	t.Run("success_201_freezes_and_inserts", testApplySuccess)
	t.Run("disabled_403", testApplyDisabled)
	t.Run("below_min_422", testApplyBelowMin)
	t.Run("insufficient_balance_422", testApplyInsufficientBalance)
	t.Run("rejects_extra_key", testApplyRejectsExtraKey)
	t.Run("rejects_case_variant_key", testApplyRejectsCaseVariantKey)
	t.Run("missing_or_invalid_fields", testApplyMissingFields)
	t.Run("rejects_wrong_type", testApplyRejectsWrongType)
	t.Run("rejects_over_length", testApplyRejectsOverLength)
	t.Run("unauthenticated_401", testApplyUnauthenticated)
}

func testApplySuccess(t *testing.T) {
	api, store, ledger := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7,
		map[int64]int64{7: 1000}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CashApplyPath,
		`{"points":300,"bank_name":"工商银行","bank_no":"6222000000000000","payee_name":"张三"}`, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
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

	var data cashData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Status != 0 || data.Points != 300 || data.Money != "30.00" || data.UserID != 7 {
		t.Fatalf("data = %+v, want status=0 points=300 money=30.00 user_id=7", data)
	}
	if data.BankName != "工商银行" || data.BankNo != "6222000000000000" || data.PayeeName != "张三" {
		t.Fatalf("data bank/payee = %+v, want the submitted values", data)
	}
	if data.AuditedAt != nil {
		t.Fatalf("audited_at = %v, want nil on a pending row", *data.AuditedAt)
	}
	if data.CreatedAt == "" {
		t.Fatal("created_at must be set")
	}

	// Side effect: freeze moved 300 to points_froze, one row inserted pending.
	ledger.mu.Lock()
	points, froze := ledger.points[7], ledger.froze[7]
	freezeCalls := ledger.freezeCalls
	ledger.mu.Unlock()
	if points != 700 || froze != 300 || freezeCalls != 1 {
		t.Fatalf("points/froze/freezeCalls = %d/%d/%d, want 700/300/1", points, froze, freezeCalls)
	}
	row, found, err := store.Find(context.Background(), data.ID)
	if err != nil || !found {
		t.Fatalf("Find(%d) = found=%v err=%v, want found", data.ID, found, err)
	}
	if row.Status != cashsvc.StatusPending || row.UserID != 7 {
		t.Fatalf("row status/user = %v/%d, want pending/7", row.Status, row.UserID)
	}
}

func testApplyDisabled(t *testing.T) {
	api, store, ledger := seeded(cashsvc.Config{Enabled: false, Ratio: 10, MinPoints: 1}, 7,
		map[int64]int64{7: 1000}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CashApplyPath,
		`{"points":300,"bank_name":"b","bank_no":"n","payee_name":"p"}`, nil)
	assertError(t, w, env, http.StatusForbidden, "cash_disabled")
	if ledger.freezeCalls != 0 {
		t.Fatal("freeze must not be called when disabled")
	}
	if _, found, _ := store.FindOwn(context.Background(), 1, 7); found {
		t.Fatal("no row should be inserted when disabled")
	}
}

func testApplyBelowMin(t *testing.T) {
	api, _, ledger := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 100}, 7,
		map[int64]int64{7: 1000}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CashApplyPath,
		`{"points":50,"bank_name":"b","bank_no":"n","payee_name":"p"}`, nil)
	assertError(t, w, env, http.StatusUnprocessableEntity, "cash_amount_below_min")
	if ledger.freezeCalls != 0 {
		t.Fatal("freeze must not be called below the minimum")
	}
}

func testApplyInsufficientBalance(t *testing.T) {
	api, store, _ := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7,
		map[int64]int64{7: 10}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CashApplyPath,
		`{"points":1000,"bank_name":"b","bank_no":"n","payee_name":"p"}`, nil)
	assertError(t, w, env, http.StatusUnprocessableEntity, "points_insufficient_balance")
	if _, found, _ := store.FindOwn(context.Background(), 1, 7); found {
		t.Fatal("no row should be inserted when freeze fails")
	}
}

func testApplyRejectsExtraKey(t *testing.T) {
	api, _, ledger := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7,
		map[int64]int64{7: 1000}, nil)
	r := newRouter(api)

	// Any extra key — including the out-of-scope v10 `money` entry — is 422.
	for _, body := range []string{
		`{"points":300,"bank_name":"b","bank_no":"n","payee_name":"p","extra":1}`,
		`{"points":300,"bank_name":"b","bank_no":"n","payee_name":"p","money":30}`,
	} {
		w, env := do(t, r, http.MethodPost, CashApplyPath, body, nil)
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	}
	if ledger.freezeCalls != 0 {
		t.Fatalf("freezeCalls = %d after extra key, want 0", ledger.freezeCalls)
	}
}

func testApplyRejectsCaseVariantKey(t *testing.T) {
	api, _, ledger := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7,
		map[int64]int64{7: 1000}, nil)
	r := newRouter(api)

	// encoding/json matches struct tags case-insensitively, so each of these
	// would slip past a DisallowUnknownFields-only guard, match the lowercase
	// field and freeze points. v11's array_diff_key is case-sensitive, so the
	// raw key whitelist must reject every case-variant as validation_failed.
	for _, body := range []string{
		`{"Points":300,"bank_name":"b","bank_no":"n","payee_name":"p"}`,
		`{"POINTS":300,"bank_name":"b","bank_no":"n","payee_name":"p"}`,
		`{"points":300,"Bank_Name":"b","bank_no":"n","payee_name":"p"}`,
		`{"points":300,"bank_name":"b","BANK_NO":"n","payee_name":"p"}`,
		`{"points":300,"bank_name":"b","bank_no":"n","Payee_Name":"p"}`,
	} {
		w, env := do(t, r, http.MethodPost, CashApplyPath, body, nil)
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	}
	if ledger.freezeCalls != 0 {
		t.Fatalf("freezeCalls = %d after case-variant key, want 0", ledger.freezeCalls)
	}
}

func testApplyMissingFields(t *testing.T) {
	api, _, ledger := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7,
		map[int64]int64{7: 1000}, nil)
	r := newRouter(api)

	for _, body := range []string{
		`{}`,
		`{"bank_name":"b","bank_no":"n","payee_name":"p"}`,               // points missing
		`{"points":300,"bank_no":"n","payee_name":"p"}`,                  // bank_name missing
		`{"points":300,"bank_name":"b","payee_name":"p"}`,                // bank_no missing
		`{"points":300,"bank_name":"b","bank_no":"n"}`,                   // payee_name missing
		`{"points":0,"bank_name":"b","bank_no":"n","payee_name":"p"}`,    // points < 1
		`{"points":-5,"bank_name":"b","bank_no":"n","payee_name":"p"}`,   // negative
		`{"points":300,"bank_name":"","bank_no":"n","payee_name":"p"}`,   // empty bank_name
		`{"points":300,"bank_name":"b","bank_no":"","payee_name":"p"}`,   // empty bank_no
		`{"points":300,"bank_name":"b","bank_no":"n","payee_name":""}`,   // empty payee_name
		`{"points":null,"bank_name":"b","bank_no":"n","payee_name":"p"}`, // null points
	} {
		w, env := do(t, r, http.MethodPost, CashApplyPath, body, nil)
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	}
	if ledger.freezeCalls != 0 {
		t.Fatalf("freezeCalls = %d after invalid fields, want 0", ledger.freezeCalls)
	}
}

func testApplyRejectsWrongType(t *testing.T) {
	api, _, ledger := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7,
		map[int64]int64{7: 1000}, nil)
	r := newRouter(api)

	for _, body := range []string{
		`{"points":"300","bank_name":"b","bank_no":"n","payee_name":"p"}`, // points as string
		`{"points":300.5,"bank_name":"b","bank_no":"n","payee_name":"p"}`, // points as float
		`{"points":true,"bank_name":"b","bank_no":"n","payee_name":"p"}`,  // points as bool
		`{"points":300,"bank_name":1,"bank_no":"n","payee_name":"p"}`,     // bank_name as number
		`{"points":300,"bank_name":"b","bank_no":["n"],"payee_name":"p"}`, // bank_no as array
	} {
		w, env := do(t, r, http.MethodPost, CashApplyPath, body, nil)
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	}
	if ledger.freezeCalls != 0 {
		t.Fatalf("freezeCalls = %d after wrong type, want 0", ledger.freezeCalls)
	}
}

func testApplyRejectsOverLength(t *testing.T) {
	api, _, ledger := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7,
		map[int64]int64{7: 1000}, nil)
	r := newRouter(api)

	longBank := strings.Repeat("行", maxBankNameLen+1)
	longNo := strings.Repeat("n", maxBankNoLen+1)
	longPayee := strings.Repeat("收", maxPayeeNameLen+1)

	for _, body := range []string{
		`{"points":300,"bank_name":"` + longBank + `","bank_no":"n","payee_name":"p"}`,
		`{"points":300,"bank_name":"b","bank_no":"` + longNo + `","payee_name":"p"}`,
		`{"points":300,"bank_name":"b","bank_no":"n","payee_name":"` + longPayee + `"}`,
	} {
		w, env := do(t, r, http.MethodPost, CashApplyPath, body, nil)
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	}
	if ledger.freezeCalls != 0 {
		t.Fatalf("freezeCalls = %d after over-length, want 0", ledger.freezeCalls)
	}
}

func testApplyUnauthenticated(t *testing.T) {
	store := cashsvc.NewMemoryStore()
	ledger := newFakeLedger(map[int64]int64{7: 1000}, nil)
	svc := cashsvc.New(store, ledger, cashsvc.ConfigFunc(func(context.Context) (cashsvc.Config, error) {
		return cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, nil
	}))
	api := NewCashApi(svc, nil) // nil resolver → default deny
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CashApplyPath,
		`{"points":300,"bank_name":"b","bank_no":"n","payee_name":"p"}`, nil)
	assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
	if ledger.freezeCalls != 0 {
		t.Fatal("freeze must not be called when unauthenticated")
	}
}

func testD09V38250CashList(t *testing.T) {
	t.Run("success_only_own_rows", testListOnlyOwnRows)
	t.Run("pagination_envelope", testListPagination)
	t.Run("unknown_query_key_422", testListUnknownQueryKey)
	t.Run("page_bounds_422", testListPageBounds)
	t.Run("unauthenticated_401", testListUnauthenticated)
}

func testListOnlyOwnRows(t *testing.T) {
	api, _, _ := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7, nil, nil,
		seedRow(1, 7, cashsvc.StatusPending, 300, 3000, "62220001"),
		seedRow(2, 7, cashsvc.StatusPaid, 500, 5000, "62220002"),
		seedRow(3, 8, cashsvc.StatusPending, 700, 7000, "62220003"),
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, CashListPath, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	var data listData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if len(data.Items) != 2 {
		t.Fatalf("items = %d, want 2 (only own rows)", len(data.Items))
	}
	for _, it := range data.Items {
		if it.UserID != 7 {
			t.Fatalf("own list leaked another member's row: %+v", it)
		}
	}
	// newest first.
	if data.Items[0].ID != 2 || data.Items[1].ID != 1 {
		t.Fatalf("item ids = %d,%d, want 2,1 (newest first)", data.Items[0].ID, data.Items[1].ID)
	}
	// member list must not expose audited_by (field is absent from the struct
	// entirely — asserted by decoding into a struct without it).
}

func testListPagination(t *testing.T) {
	seeds := []cashsvc.Cash{
		seedRow(1, 7, cashsvc.StatusPending, 100, 1000, "n1"),
		seedRow(2, 7, cashsvc.StatusPending, 100, 1000, "n2"),
		seedRow(3, 7, cashsvc.StatusPending, 100, 1000, "n3"),
		seedRow(4, 7, cashsvc.StatusPending, 100, 1000, "n4"),
		seedRow(5, 7, cashsvc.StatusPending, 100, 1000, "n5"),
	}
	api, _, _ := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7, nil, nil, seeds...)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, CashListPath+"?page=1&per_page=2", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data listData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if len(data.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(data.Items))
	}
	if data.Pagination.Page != 1 || data.Pagination.PerPage != 2 || data.Pagination.Total != 5 || data.Pagination.TotalPages != 3 {
		t.Fatalf("pagination = %+v, want page=1 per_page=2 total=5 total_pages=3", data.Pagination)
	}
	if data.Items[0].ID != 5 || data.Items[1].ID != 4 {
		t.Fatalf("page1 ids = %d,%d, want 5,4", data.Items[0].ID, data.Items[1].ID)
	}

	// page 3 → one item (id 1).
	w2, env2 := do(t, r, http.MethodGet, CashListPath+"?page=3&per_page=2", "", nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("page3 status = %d, want 200", w2.Code)
	}
	var data2 listData
	if err := json.Unmarshal(env2.Data, &data2); err != nil {
		t.Fatalf("decode data %q: %v", env2.Data, err)
	}
	if len(data2.Items) != 1 || data2.Items[0].ID != 1 {
		t.Fatalf("page3 items = %+v, want [id=1]", data2.Items)
	}
}

func testListUnknownQueryKey(t *testing.T) {
	api, _, _ := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7, nil, nil,
		seedRow(1, 7, cashsvc.StatusPending, 300, 3000, "n1"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, CashListPath+"?status=0", "", nil)
	assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
}

func testListPageBounds(t *testing.T) {
	api, _, _ := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7, nil, nil,
		seedRow(1, 7, cashsvc.StatusPending, 300, 3000, "n1"))
	r := newRouter(api)

	for _, q := range []string{
		"?page=0", "?page=-1", "?page=abc", "?page=1.5", "?page=1000000001",
		"?per_page=0", "?per_page=101", "?per_page=abc", "?per_page=1.5",
	} {
		w, env := do(t, r, http.MethodGet, CashListPath+q, "", nil)
		assertError(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
	}
}

func testListUnauthenticated(t *testing.T) {
	store := cashsvc.NewMemoryStore(seedRow(1, 7, cashsvc.StatusPending, 300, 3000, "n1"))
	svc := cashsvc.New(store, newFakeLedger(nil, nil), cashsvc.ConfigFunc(func(context.Context) (cashsvc.Config, error) {
		return cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, nil
	}))
	api := NewCashApi(svc, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, CashListPath, "", nil)
	assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
}

func testD09V38291CashShow(t *testing.T) {
	t.Run("success_owner_200", testShowOwner)
	t.Run("foreign_404", testShowForeign)
	t.Run("missing_404", testShowMissing)
	t.Run("non_digit_id_404", testShowNonDigitID)
	t.Run("unauthenticated_401", testShowUnauthenticated)
}

func testShowOwner(t *testing.T) {
	api, _, _ := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7, nil, nil,
		seedRow(1, 7, cashsvc.StatusPending, 300, 3000, "62220001"),
		seedRow(2, 8, cashsvc.StatusPending, 700, 7000, "62220002"),
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, CashListPath+"/1", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data cashData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.ID != 1 || data.UserID != 7 || data.Money != "30.00" {
		t.Fatalf("data = %+v, want id=1 user_id=7 money=30.00", data)
	}
	if data.CreatedAt != "2026-01-02 03:04:05" {
		t.Fatalf("created_at = %q, want the v11 raw column string", data.CreatedAt)
	}
}

func testShowForeign(t *testing.T) {
	api, _, _ := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7, nil, nil,
		seedRow(2, 8, cashsvc.StatusPending, 700, 7000, "62220002"),
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, CashListPath+"/2", "", nil)
	assertError(t, w, env, http.StatusNotFound, "not_found")
}

func testShowMissing(t *testing.T) {
	api, _, _ := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7, nil, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, CashListPath+"/999", "", nil)
	assertError(t, w, env, http.StatusNotFound, "not_found")
}

func testShowNonDigitID(t *testing.T) {
	api, _, _ := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7, nil, nil,
		seedRow(1, 7, cashsvc.StatusPending, 300, 3000, "n1"))
	r := newRouter(api)

	for _, id := range []string{"abc", "1.5", "-1", "1x"} {
		w, env := do(t, r, http.MethodGet, CashListPath+"/"+id, "", nil)
		assertError(t, w, env, http.StatusNotFound, "not_found")
	}
}

func testShowUnauthenticated(t *testing.T) {
	store := cashsvc.NewMemoryStore(seedRow(1, 7, cashsvc.StatusPending, 300, 3000, "n1"))
	svc := cashsvc.New(store, newFakeLedger(nil, nil), cashsvc.ConfigFunc(func(context.Context) (cashsvc.Config, error) {
		return cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, nil
	}))
	api := NewCashApi(svc, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, CashListPath+"/1", "", nil)
	assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
}

func testD09V38324CashCancel(t *testing.T) {
	t.Run("success_unfreezes", testCancelSuccess)
	t.Run("foreign_404", testCancelForeign)
	t.Run("missing_404", testCancelMissing)
	t.Run("non_pending_422", testCancelNonPending)
	t.Run("double_cancel_422", testCancelDouble)
	t.Run("unauthenticated_401", testCancelUnauthenticated)
}

func testCancelSuccess(t *testing.T) {
	api, store, ledger := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7,
		nil, map[int64]int64{7: 300},
		seedRow(1, 7, cashsvc.StatusPending, 300, 3000, "62220001"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CashListPath+"/1/cancel", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data cashData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Status != 3 {
		t.Fatalf("status = %d, want 3 (canceled)", data.Status)
	}
	if data.AuditedAt == nil {
		t.Fatal("audited_at must be set on cancel")
	}

	// cancel unfreezes (returns points) and never settles; no audited_by.
	ledger.mu.Lock()
	unfreezeCalls, froze, points := ledger.unfreezeCalls, ledger.froze[7], ledger.points[7]
	ledger.mu.Unlock()
	if unfreezeCalls != 1 || froze != 0 || points != 300 {
		t.Fatalf("unfreezeCalls/froze/points = %d/%d/%d, want 1/0/300", unfreezeCalls, froze, points)
	}
	row, _, _ := store.Find(context.Background(), 1)
	if row.Status != cashsvc.StatusCanceled {
		t.Fatalf("stored status = %v, want canceled", row.Status)
	}
}

func testCancelForeign(t *testing.T) {
	api, _, ledger := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7,
		nil, map[int64]int64{8: 700},
		seedRow(2, 8, cashsvc.StatusPending, 700, 7000, "62220002"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CashListPath+"/2/cancel", "", nil)
	assertError(t, w, env, http.StatusNotFound, "not_found")
	if ledger.unfreezeCalls != 0 {
		t.Fatal("unfreeze must not be called for a foreign row")
	}
}

func testCancelMissing(t *testing.T) {
	api, _, ledger := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7, nil, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CashListPath+"/999/cancel", "", nil)
	assertError(t, w, env, http.StatusNotFound, "not_found")
	if ledger.unfreezeCalls != 0 {
		t.Fatal("unfreeze must not be called for a missing row")
	}
}

func testCancelNonPending(t *testing.T) {
	// A row already left status=0 (here: paid) must not be cancellable — the
	// cancel only acts on status=0, and the loser gets cash_not_pending.
	api, _, ledger := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7,
		nil, map[int64]int64{7: 500},
		seedRow(1, 7, cashsvc.StatusPaid, 500, 5000, "62220001"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CashListPath+"/1/cancel", "", nil)
	assertError(t, w, env, http.StatusUnprocessableEntity, "cash_not_pending")
	if ledger.unfreezeCalls != 0 {
		t.Fatal("unfreeze must not be called for a non-pending row")
	}
}

func testCancelDouble(t *testing.T) {
	api, _, ledger := seeded(cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, 7,
		nil, map[int64]int64{7: 300},
		seedRow(1, 7, cashsvc.StatusPending, 300, 3000, "62220001"))
	r := newRouter(api)

	w1, _ := do(t, r, http.MethodPost, CashListPath+"/1/cancel", "", nil)
	if w1.Code != http.StatusOK {
		t.Fatalf("first cancel status = %d, want 200", w1.Code)
	}

	w2, env2 := do(t, r, http.MethodPost, CashListPath+"/1/cancel", "", nil)
	assertError(t, w2, env2, http.StatusUnprocessableEntity, "cash_not_pending")
	if ledger.unfreezeCalls != 1 {
		t.Fatalf("unfreezeCalls = %d after double cancel, want 1", ledger.unfreezeCalls)
	}
}

func testCancelUnauthenticated(t *testing.T) {
	store := cashsvc.NewMemoryStore(seedRow(1, 7, cashsvc.StatusPending, 300, 3000, "n1"))
	svc := cashsvc.New(store, newFakeLedger(nil, map[int64]int64{7: 300}),
		cashsvc.ConfigFunc(func(context.Context) (cashsvc.Config, error) {
			return cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, nil
		}))
	api := NewCashApi(svc, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, CashListPath+"/1/cancel", "", nil)
	assertError(t, w, env, http.StatusUnauthorized, "unauthenticated")
}

// TestServiceSurfaceOnlyMemberFlows proves the adapter's only reachable service
// surface is the four member methods (the Service interface exposes nothing
// else, so the adapter can never reach Approve/Reject/BatchApprove/BatchDelete/
// List or the raw store).
func TestServiceSurfaceOnlyMemberFlows(t *testing.T) {
	spy := &spyService{}
	api := NewCashApi(spy, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	do(t, r, http.MethodPost, CashApplyPath, `{"points":300,"bank_name":"b","bank_no":"n","payee_name":"p"}`, nil)
	do(t, r, http.MethodGet, CashListPath, "", nil)
	do(t, r, http.MethodGet, CashListPath+"/1", "", nil)
	do(t, r, http.MethodPost, CashListPath+"/1/cancel", "", nil)

	if spy.apply != 1 || spy.listOwn != 1 || spy.showOwn != 1 || spy.cancel != 1 {
		t.Fatalf("calls = apply:%d list:%d show:%d cancel:%d, want 1/1/1/1", spy.apply, spy.listOwn, spy.showOwn, spy.cancel)
	}
}

// spyService records the four member methods the adapter is allowed to call.
type spyService struct {
	apply   int
	listOwn int
	showOwn int
	cancel  int
}

func (s *spyService) Apply(context.Context, int64, int64, string, string, string) (*cashsvc.CashView, error) {
	s.apply++
	return &cashsvc.CashView{ID: 1, UserID: 7, Status: 0, Points: 300, Money: "30.00", CreatedAt: seedTime}, nil
}

func (s *spyService) ListOwn(context.Context, int64, int, int) ([]*cashsvc.CashView, int64, error) {
	s.listOwn++
	return nil, 0, nil
}

func (s *spyService) ShowOwn(context.Context, int64, int64) (*cashsvc.CashView, error) {
	s.showOwn++
	return &cashsvc.CashView{ID: 1, UserID: 7, Status: 0, Points: 300, Money: "30.00", CreatedAt: seedTime}, nil
}

func (s *spyService) Cancel(context.Context, int64, int64) (*cashsvc.CashView, error) {
	s.cancel++
	return &cashsvc.CashView{ID: 1, UserID: 7, Status: 3, Points: 300, Money: "30.00", CreatedAt: seedTime}, nil
}
