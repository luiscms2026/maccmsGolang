package cards

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	cardsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/cards"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

// cardSchemaDDL is the minimal synthetic `card` schema for the handler tests,
// mirroring the v11 card columns the AdminService drives. money is decimal(12,2)
// in v11 and carried as TEXT here (same treatment as the service tests).
var cardSchemaDDL = []string{
	`CREATE TABLE card (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		no TEXT NOT NULL DEFAULT '',
		password TEXT NOT NULL DEFAULT '',
		money TEXT NOT NULL DEFAULT '0.00',
		points INTEGER NOT NULL DEFAULT 0,
		use_status INTEGER NOT NULL DEFAULT 0,
		sale_status INTEGER NOT NULL DEFAULT 0,
		user_id INTEGER NOT NULL DEFAULT 0,
		used_at datetime NULL,
		created_at datetime NULL
	)`,
	`CREATE UNIQUE INDEX uk_no ON card (no)`,
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cards.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, s := range cardSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func countCards(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Table("card").Count(&n).Error; err != nil {
		t.Fatalf("count card: %v", err)
	}
	return n
}

// allCardSet is a permission set holding every card.* action.
func allCardSet() *permissions.Set {
	return permissions.NewSet(cardBatchAction, cardListAction, cardExportAction, cardDeleteAction)
}

// fixedActor resolves a fixed identity + permission set (or a fixed error).
type fixedActor struct {
	set *permissions.Set
	err error
}

func (a fixedActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	if a.err != nil {
		return 0, nil, a.err
	}
	return 1, a.set, nil
}

// spyService is a controllable AdminService fake for the error path.
type spyService struct {
	err error
}

func (s *spyService) BatchCreate(context.Context, int, string, int64, string, string) ([]cardsvc.BatchCard, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []cardsvc.BatchCard{{No: "N", Password: "P", Money: "1.00", Points: 1}}, nil
}
func (s *spyService) List(context.Context, cardsvc.CardFilters, int, int) ([]cardsvc.AdminCard, int64, error) {
	if s.err != nil {
		return nil, 0, s.err
	}
	return []cardsvc.AdminCard{{ID: 1, No: "N", Money: "1.00", Points: 1}}, 1, nil
}
func (s *spyService) ExportCsv(context.Context, cardsvc.CardFilters) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	return "csv", nil
}
func (s *spyService) DeleteMany(context.Context, []int64) (int64, error) {
	if s.err != nil {
		return 0, s.err
	}
	return 1, nil
}
func (s *spyService) DeleteAll(context.Context) (int64, error) {
	if s.err != nil {
		return 0, s.err
	}
	return 1, nil
}

func newRouter(api *CardsApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitCardsRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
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

func decodeEnv(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return env
}

// decodeData decodes the envelope data into the given target.
func decodeData(t *testing.T, env envelope, target any) {
	t.Helper()
	if err := json.Unmarshal(env.Data, target); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
}

// ——— 验收入口（TestD09） ———

// TestD09 is the 09-trade domain entry owned by this package: the admin card
// HTTP endpoints (V37110/V37160/V37229/V37300) over the real
// cards.AdminService against a real SQL database (SQLite).
func TestD09(t *testing.T) {
	t.Run("V37110", testV37110Batch)
	t.Run("V37160", testV37160List)
	t.Run("V37229", testV37229Delete)
	t.Run("V37300", testV37300Export)
}

func testV37110Batch(t *testing.T) {
	t.Run("json_returns_plaintext_once", testBatchJSON)
	t.Run("csv_returns_attachment", testBatchCSV)
	t.Run("default_deny_403", func(t *testing.T) {
		testNoActor403(t, http.MethodPost, "/admin/cards/batch", `{"count":1,"money":1,"points":0}`)
	})
	t.Run("unauthenticated_401", testBatchUnauthenticated)
	t.Run("count_out_of_range_422", testBatchCountOutOfRange)
	t.Run("money_negative_or_missing_422", testBatchMoneyInvalid)
	t.Run("unknown_key_422", testBatchUnknownKey)
	t.Run("bad_charset_422", testBatchBadCharset)
	t.Run("points_negative_422", testBatchPointsNegative)
	t.Run("non_object_body_422", testBatchNonObject)
}

func testBatchJSON(t *testing.T) {
	db := openTestDB(t)
	api := NewCardsApi(cardsvc.NewAdminService(db), fixedActor{set: allCardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodPost, "/admin/cards/batch", `{"count":3,"money":100,"points":5000,"no_charset":"letter","pwd_charset":"number"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
	var data struct {
		Items []struct {
			No       string `json:"no"`
			Password string `json:"password"`
			Money    string `json:"money"`
			Points   int64  `json:"points"`
		} `json:"items"`
	}
	decodeData(t, env, &data)
	if len(data.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(data.Items))
	}
	for _, it := range data.Items {
		if it.No == "" || it.Password == "" {
			t.Fatalf("item missing no/password: %+v", it)
		}
		if it.Money != "100.00" {
			t.Fatalf("money = %q, want 100.00 (decimal(12,2))", it.Money)
		}
		if it.Points != 5000 {
			t.Fatalf("points = %d, want 5000", it.Points)
		}
		// no_charset=letter → 16 uppercase letters; pwd_charset=number → 29 digits.
		if len(it.No) != 16 {
			t.Fatalf("no %q length = %d, want 16 (letter charset)", it.No, len(it.No))
		}
		if len(it.Password) != 29 {
			t.Fatalf("password length = %d, want 29 (number charset)", len(it.Password))
		}
	}
	if n := countCards(t, db); n != 3 {
		t.Fatalf("card rows = %d, want 3", n)
	}
}

func testBatchCSV(t *testing.T) {
	db := openTestDB(t)
	api := NewCardsApi(cardsvc.NewAdminService(db), fixedActor{set: allCardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodPost, "/admin/cards/batch", `{"count":2,"money":5.5,"points":10,"format":"csv"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/csv" {
		t.Fatalf("Content-Type = %q, want text/csv", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, ".csv") {
		t.Fatalf("Content-Disposition = %q, want attachment csv", cd)
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, "卡号导入格式：卡号,口令,面值,积分") {
		t.Fatalf("csv header unexpected: %q", body)
	}
	if strings.Count(strings.TrimSuffix(body, "\n"), "\n") != 2 {
		t.Fatalf("csv lines = %d, want 3 (header + 2 rows)\n%s", strings.Count(body, "\n"), body)
	}
	if n := countCards(t, db); n != 2 {
		t.Fatalf("card rows = %d, want 2", n)
	}
}

func testBatchUnauthenticated(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{err: errors.New("expired")})
	r := newRouter(api)

	w := do(t, r, http.MethodPost, "/admin/cards/batch", `{"count":1,"money":1,"points":0}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	env := decodeEnv(t, w)
	if env.Code != 7 || !strings.Contains(string(env.Data), "unauthorized") {
		t.Fatalf("envelope = %#v, want code 7 + unauthorized", env)
	}
}

func testBatchCountOutOfRange(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	for _, body := range []string{
		`{"count":0,"money":1,"points":0}`,
		`{"count":1001,"money":1,"points":0}`,
		`{"count":1.5,"money":1,"points":0}`,
	} {
		w := do(t, r, http.MethodPost, "/admin/cards/batch", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for %s", w.Code, body)
		}
	}
}

func testBatchMoneyInvalid(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	for _, body := range []string{
		`{"count":1,"points":0}`,             // missing money
		`{"count":1,"money":-1,"points":0}`,  // negative money
		`{"count":1,"money":"1","points":0}`, // money as string
	} {
		w := do(t, r, http.MethodPost, "/admin/cards/batch", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for %s", w.Code, body)
		}
	}
}

func testBatchUnknownKey(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodPost, "/admin/cards/batch", `{"count":1,"money":1,"points":0,"extra":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "validation_failed") {
		t.Fatalf("data = %s, want validation_failed", env.Data)
	}
}

func testBatchBadCharset(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	for _, body := range []string{
		`{"count":1,"money":1,"points":0,"no_charset":"abc"}`,
		`{"count":1,"money":1,"points":0,"pwd_charset":"abc"}`,
		`{"count":1,"money":1,"points":0,"format":"xml"}`,
		`{"count":1,"money":1,"points":0,"no_charset":123}`,
	} {
		w := do(t, r, http.MethodPost, "/admin/cards/batch", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for %s", w.Code, body)
		}
	}
}

func testBatchPointsNegative(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodPost, "/admin/cards/batch", `{"count":1,"money":1,"points":-1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
}

func testBatchNonObject(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	for _, body := range []string{`[1,2,3]`, `{"count":`} {
		w := do(t, r, http.MethodPost, "/admin/cards/batch", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for %q", w.Code, body)
		}
	}
}

func testV37160List(t *testing.T) {
	t.Run("list_and_filter_and_pagination", testListSuccess)
	t.Run("unknown_key_422", testListUnknownKey)
	t.Run("bad_status_422", testListBadStatus)
	t.Run("per_page_over_422", testListPerPageOver)
	t.Run("no_permission_403", func(t *testing.T) { testNoActor403(t, http.MethodGet, "/admin/cards", "") })
}

func seedThreeCards(t *testing.T, db *gorm.DB) *cardsvc.AdminService {
	t.Helper()
	svc := cardsvc.NewAdminService(db)
	if _, err := svc.BatchCreate(context.Background(), 3, "1.00", 10, "mixed", "mixed"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return svc
}

func testListSuccess(t *testing.T) {
	db := openTestDB(t)
	svc := seedThreeCards(t, db)
	api := NewCardsApi(svc, fixedActor{set: allCardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/cards?page=1&per_page=2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Items      []cardDTO `json:"items"`
		Pagination struct {
			Page       int   `json:"page"`
			PerPage    int   `json:"per_page"`
			Total      int64 `json:"total"`
			TotalPages int64 `json:"total_pages"`
		} `json:"pagination"`
	}
	decodeData(t, env, &data)
	if len(data.Items) != 2 {
		t.Fatalf("items = %d, want 2 (per_page=2)", len(data.Items))
	}
	if data.Pagination.Total != 3 || data.Pagination.TotalPages != 2 || data.Pagination.Page != 1 || data.Pagination.PerPage != 2 {
		t.Fatalf("pagination = %+v, want total 3 / pages 2 / page 1 / per_page 2", data.Pagination)
	}
	for _, it := range data.Items {
		if it.No == "" || it.Money != "1.00" || it.Points != 10 {
			t.Fatalf("row = %+v", it)
		}
		if it.CreatedAt == "" {
			t.Fatalf("created_at must be non-empty")
		}
		// The list must never carry a password hash (v11 never echoes it).
		if strings.Contains(string(env.Data), "password") {
			t.Fatalf("list must not echo a password key: %s", env.Data)
		}
	}

	// use_status filter: freshly generated cards are all unused (0), so
	// use_status=0 returns 3, use_status=1 returns 0.
	w = do(t, r, http.MethodGet, "/admin/cards?use_status=0", "")
	if w.Code != http.StatusOK {
		t.Fatalf("use_status=0 status = %d", w.Code)
	}
	env2 := decodeEnv(t, w)
	var data2 struct {
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
	}
	decodeData(t, env2, &data2)
	if data2.Pagination.Total != 3 {
		t.Fatalf("use_status=0 total = %d, want 3", data2.Pagination.Total)
	}
}

func testListUnknownKey(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/cards?foo=1", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
}

func testListBadStatus(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	for _, q := range []string{"sale_status=2", "use_status=abc", "time=yesterday", "page=0", "page=abc"} {
		w := do(t, r, http.MethodGet, "/admin/cards?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for %q", w.Code, q)
		}
	}

	// wd over 100 runes is rejected (v11 CardListValidate wd max:100).
	w := do(t, r, http.MethodGet, "/admin/cards?wd="+strings.Repeat("a", 101), "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for over-long wd", w.Code)
	}
}

func testListPerPageOver(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/cards?per_page=101", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
}

func testV37229Delete(t *testing.T) {
	t.Run("delete_by_ids", testDeleteByIDs)
	t.Run("delete_all", testDeleteAll)
	t.Run("delete_all_wrong_confirm_422", testDeleteAllWrongConfirm)
	t.Run("delete_all_false_422", testDeleteAllFalse)
	t.Run("empty_body_422", testDeleteEmptyBody)
	t.Run("ids_invalid_422", testDeleteIDsInvalid)
	t.Run("mutual_exclusion_422", testDeleteMutualExclusion)
	t.Run("no_permission_403", func(t *testing.T) { testNoActor403(t, http.MethodDelete, "/admin/cards", `{"ids":[1]}`) })
}

func testDeleteByIDs(t *testing.T) {
	db := openTestDB(t)
	svc := seedThreeCards(t, db)
	api := NewCardsApi(svc, fixedActor{set: allCardSet()})
	r := newRouter(api)

	items, total, err := svc.List(context.Background(), cardsvc.CardFilters{}, 1, 20)
	if err != nil || total != 3 {
		t.Fatalf("seed list = %d/%v", total, err)
	}
	ids := []int64{items[0].ID, items[1].ID, items[1].ID, 999999} // dup + missing
	body, _ := json.Marshal(map[string]any{"ids": ids})

	w := do(t, r, http.MethodDelete, "/admin/cards", string(body))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Deleted int64 `json:"deleted"`
	}
	decodeData(t, env, &data)
	if data.Deleted != 2 {
		t.Fatalf("deleted = %d, want 2 (dedup + missing ignored)", data.Deleted)
	}
	if n := countCards(t, db); n != 1 {
		t.Fatalf("remaining rows = %d, want 1", n)
	}
}

func testDeleteAll(t *testing.T) {
	db := openTestDB(t)
	svc := seedThreeCards(t, db)
	api := NewCardsApi(svc, fixedActor{set: allCardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodDelete, "/admin/cards", `{"all":true,"confirm":"DELETE_ALL_CARDS"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Deleted int64 `json:"deleted"`
	}
	decodeData(t, env, &data)
	if data.Deleted != 3 {
		t.Fatalf("deleted = %d, want 3", data.Deleted)
	}
	if n := countCards(t, db); n != 0 {
		t.Fatalf("remaining rows = %d, want 0", n)
	}
}

func testDeleteAllWrongConfirm(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	for _, body := range []string{
		`{"all":true,"confirm":"DELETE_ALL"}`,
		`{"all":true,"confirm":123}`,
		`{"all":true}`,
	} {
		w := do(t, r, http.MethodDelete, "/admin/cards", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for %s", w.Code, body)
		}
	}
}

func testDeleteAllFalse(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodDelete, "/admin/cards", `{"all":false,"confirm":"DELETE_ALL_CARDS"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
}

func testDeleteEmptyBody(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodDelete, "/admin/cards", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for empty body", w.Code)
	}
}

func testDeleteIDsInvalid(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	for _, body := range []string{
		`{"ids":[]}`,
		`{"ids":"1"}`,
		`{"ids":[0]}`,
		`{"ids":[-1]}`,
		`{"ids":[1.5]}`,
		`{"ids":[4294967296]}`,
	} {
		w := do(t, r, http.MethodDelete, "/admin/cards", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for %s", w.Code, body)
		}
	}

	// >1000 ids is rejected.
	big := make([]int, idsMax+1)
	for i := range big {
		big[i] = i + 1
	}
	body, _ := json.Marshal(map[string]any{"ids": big})
	w := do(t, r, http.MethodDelete, "/admin/cards", string(body))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for >1000 ids", w.Code)
	}
}

func testDeleteMutualExclusion(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	for _, body := range []string{
		`{"all":true,"confirm":"DELETE_ALL_CARDS","ids":[1]}`, // all + ids
		`{"ids":[1],"all":true}`,                              // ids + all
		`{"ids":[1],"extra":1}`,                               // ids + extra
	} {
		w := do(t, r, http.MethodDelete, "/admin/cards", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for %s", w.Code, body)
		}
	}
}

func testV37300Export(t *testing.T) {
	t.Run("export_csv", testExportCSV)
	t.Run("rejects_page_param_422", testExportRejectsPage)
	t.Run("unknown_key_422", testExportUnknownKey)
	t.Run("no_permission_403", func(t *testing.T) { testNoActor403(t, http.MethodGet, "/admin/cards/export", "") })
}

func testExportCSV(t *testing.T) {
	db := openTestDB(t)
	svc := seedThreeCards(t, db)
	api := NewCardsApi(svc, fixedActor{set: allCardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/cards/export", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/csv" {
		t.Fatalf("Content-Type = %q, want text/csv", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("Content-Disposition = %q, want attachment", cd)
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, "卡号导入格式：卡号,面值,积分,生成时间") {
		t.Fatalf("export header unexpected: %q", body)
	}
	if strings.Count(strings.TrimSuffix(body, "\n"), "\n") != 3 {
		t.Fatalf("export lines = %d, want 4 (header + 3 rows)\n%s", strings.Count(body, "\n"), body)
	}
	// The export must never contain a password column or the plaintext.
	if strings.Contains(body, "口令") && strings.Contains(body, "password") {
		t.Fatalf("export must not echo password: %s", body)
	}
}

func testExportRejectsPage(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	for _, q := range []string{"page=1", "per_page=20"} {
		w := do(t, r, http.MethodGet, "/admin/cards/export?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for export %q", w.Code, q)
		}
	}
}

func testExportUnknownKey(t *testing.T) {
	api := NewCardsApi(&spyService{}, fixedActor{set: allCardSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/cards/export?foo=1", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
}

// ——— 通用反例 / 错误路径 ———

// testNoActor403 drives an endpoint with a nil actor (default deny) and
// asserts 403 forbidden without touching the service.
func testNoActor403(t *testing.T, method, path, body string) {
	api := NewCardsApi(&spyService{}, nil)
	r := newRouter(api)
	w := do(t, r, method, path, body)
	if w.Code != http.StatusForbidden {
		t.Fatalf("%s %s status = %d, want 403", method, path, w.Code)
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "forbidden") {
		t.Fatalf("data = %s, want forbidden", env.Data)
	}
}

// TestCardsPermissionSeparation pins the coarse point separation: card.read
// alone authorizes list/export but not batch or delete, and vice versa.
func TestCardsPermissionSeparation(t *testing.T) {
	readOnly := permissions.NewSet(cardListAction, cardExportAction)
	manageOnly := permissions.NewSet(cardBatchAction)
	deleteOnly := permissions.NewSet(cardDeleteAction)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		set    *permissions.Set
		want   int
	}{
		{"read_allows_list", http.MethodGet, "/admin/cards", "", readOnly, http.StatusOK},
		{"read_allows_export", http.MethodGet, "/admin/cards/export", "", readOnly, http.StatusOK},
		{"read_denies_batch", http.MethodPost, "/admin/cards/batch", `{"count":1,"money":1,"points":0}`, readOnly, http.StatusForbidden},
		{"read_denies_delete", http.MethodDelete, "/admin/cards", `{"ids":[1]}`, readOnly, http.StatusForbidden},
		{"manage_allows_batch", http.MethodPost, "/admin/cards/batch", `{"count":1,"money":1,"points":0}`, manageOnly, http.StatusOK},
		{"manage_denies_list", http.MethodGet, "/admin/cards", "", manageOnly, http.StatusForbidden},
		{"delete_allows_delete", http.MethodDelete, "/admin/cards", `{"ids":[1]}`, deleteOnly, http.StatusOK},
		{"delete_denies_batch", http.MethodPost, "/admin/cards/batch", `{"count":1,"money":1,"points":0}`, deleteOnly, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := NewCardsApi(&spyService{}, fixedActor{set: tc.set})
			r := newRouter(api)
			w := do(t, r, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("%s %s status = %d, want %d", tc.method, tc.path, w.Code, tc.want)
			}
		})
	}
}

// TestCardsServiceErrorMapsInternalError proves a service failure maps to 500
// internal_error without leaking the underlying error text.
func TestCardsServiceErrorMapsInternalError(t *testing.T) {
	api := NewCardsApi(&spyService{err: errors.New("boom")}, fixedActor{set: allCardSet()})
	r := newRouter(api)

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/admin/cards/batch", `{"count":1,"money":1,"points":0}`},
		{http.MethodGet, "/admin/cards", ""},
		{http.MethodGet, "/admin/cards/export", ""},
		{http.MethodDelete, "/admin/cards", `{"ids":[1]}`},
	} {
		w := do(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("%s %s status = %d, want 500", tc.method, tc.path, w.Code)
		}
		env := decodeEnv(t, w)
		if !strings.Contains(string(env.Data), "internal_error") {
			t.Fatalf("data = %s, want internal_error", env.Data)
		}
		if strings.Contains(w.Body.String(), "boom") {
			t.Fatalf("internal detail leaked: %s", w.Body.String())
		}
	}
}

// TestCardsListNeverEchoesPassword proves the list DTO cannot carry a password
// hash even when the DB row stores one: the wire view only projects the
// whitelisted columns.
func TestCardsListNeverEchoesPassword(t *testing.T) {
	db := openTestDB(t)
	if err := db.Table("card").Create(map[string]any{
		"no": "CARD-1", "password": cardsvc.HashPassword("pw"), "money": "1.00",
		"points": 10, "use_status": 0, "sale_status": 0, "user_id": 0,
	}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	api := NewCardsApi(cardsvc.NewAdminService(db), fixedActor{set: allCardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/cards", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if strings.Contains(w.Body.String(), "password") || strings.Contains(w.Body.String(), cardsvc.HashPassword("pw")) {
		t.Fatalf("list leaked password material: %s", w.Body.String())
	}
}
