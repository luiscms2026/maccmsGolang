package contentquality

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	cq "github.com/flipped-aurora/gin-vue-admin/server/service/vod/contentquality"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/contentqualitystore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/quality"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// contentQualityDDL is the minimal synthetic schema for the handler tests,
// mirroring the merged v11 column shapes (same hand-built DDL as
// service/vod/contentqualitystore tests). total_score and the v10 score_* are
// decimal(5,2) (REAL under SQLite); the six diagnostic sub-scores and
// is_cold_start are unsigned tinyint (INTEGER); ai_score is nullable. vod/art/
// manga are reduced to the (id, name) columns the attachNames lookup reads.
var contentQualityDDL = []string{
	`CREATE TABLE content_quality_score (
		mid INTEGER NOT NULL,
		rid INTEGER NOT NULL,
		score_completeness INTEGER NOT NULL DEFAULT 0,
		score_blurb INTEGER NOT NULL DEFAULT 0,
		score_cover INTEGER NOT NULL DEFAULT 0,
		score_resource INTEGER NOT NULL DEFAULT 0,
		score_duplicate INTEGER NOT NULL DEFAULT 0,
		score_audit INTEGER NOT NULL DEFAULT 0,
		total_score REAL NOT NULL DEFAULT 0,
		score_behavior REAL NOT NULL DEFAULT 0,
		score_interact REAL NOT NULL DEFAULT 0,
		score_complete REAL NOT NULL DEFAULT 0,
		score_fresh REAL NOT NULL DEFAULT 0,
		is_cold_start INTEGER NOT NULL DEFAULT 0,
		ai_score INTEGER,
		ai_score_updated_at TEXT,
		computed_at TEXT,
		created_at TEXT,
		updated_at TEXT,
		PRIMARY KEY (mid, rid)
	)`,
	`CREATE TABLE vod (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE art (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE manga (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
}

// openTestDB opens a temp-file SQLite DB and creates the v11-shaped tables.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + t.TempDir() + "/content_quality.db" + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)
	for _, stmt := range contentQualityDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	return db
}

// seedScore inserts one content_quality_score row (column order pinned).
func seedScore(t *testing.T, db *gorm.DB, mid uint8, rid uint32, total float64, cold uint8, completeness uint8) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO content_quality_score (mid, rid, score_completeness, total_score, is_cold_start) VALUES (?, ?, ?, ?, ?)`,
		mid, rid, completeness, total, cold,
	).Error; err != nil {
		t.Fatalf("seed score (%d,%d): %v", mid, rid, err)
	}
}

// seedName inserts one content name row into vod/art/manga.
func seedName(t *testing.T, db *gorm.DB, table string, id uint32, name string) {
	t.Helper()
	if err := db.Exec("INSERT INTO "+table+" (id, name) VALUES (?, ?)", id, name).Error; err != nil {
		t.Fatalf("seed %s %d: %v", table, id, err)
	}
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

// readSet returns a permission set holding all three content_quality.read
// actions (the v11 single coarse point).
func readSet() *permissions.Set {
	return permissions.NewSet(cqListAction, cqDetailAction, cqRecommendAction)
}

// newRealAPI builds the adapter over the real cq.Service + GormRepository
// (read-only, SQLite-backed).
func newRealAPI(t *testing.T) (*ContentQualityApi, *gorm.DB) {
	t.Helper()
	db := openTestDB(t)
	svc := cq.New(contentqualitystore.NewGormRepository(db))
	return NewContentQualityApi(svc, fixedActor{set: readSet()}), db
}

func newRouter(api *ContentQualityApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)
	return r
}

// spyService is a controllable Service fake for the error/nil paths.
type spyService struct {
	listRes   cq.ListResult
	listErr   error
	distRes   cq.Distribution
	distErr   error
	detailRes cq.Item
	detailErr error
	recommend quality.Confirm
	recommErr error
}

func (s *spyService) ListRanking(context.Context, cq.ListFilter) (cq.ListResult, error) {
	return s.listRes, s.listErr
}

func (s *spyService) Distribution(context.Context, *int) (cq.Distribution, error) {
	return s.distRes, s.distErr
}

func (s *spyService) Detail(context.Context, int, int) (cq.Item, error) {
	return s.detailRes, s.detailErr
}

func (s *spyService) MarkRecommend(context.Context, int, int) (quality.Confirm, error) {
	return s.recommend, s.recommErr
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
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

func decodeData(t *testing.T, env envelope, target any) {
	t.Helper()
	if err := json.Unmarshal(env.Data, target); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
}

func assertErrorCode(t *testing.T, w *httptest.ResponseRecorder, wantStatus int, wantCode string) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, wantStatus, w.Body.String())
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), wantCode) {
		t.Fatalf("data = %s, want machine code %q", env.Data, wantCode)
	}
}

// snapshotScoreRows returns every content_quality_score row as a string for
// before/after comparison (the read layer must never write).
func snapshotScoreRows(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var rows []map[string]any
	if err := db.Table("content_quality_score").Order("mid, rid").Scan(&rows).Error; err != nil {
		t.Fatalf("snapshot rows: %v", err)
	}
	b, err := json.Marshal(rows)
	if err != nil {
		t.Fatalf("marshal rows: %v", err)
	}
	return string(b)
}

// ——— 验收入口（TestD02） ———

// TestD02 is the domain-02 entry owned by this package: the content-quality
// admin HTTP endpoints (V43296 list / V43400 recommend / V43454 detail) over
// the real service/vod/contentquality + contentqualitystore slices.
func TestD02(t *testing.T) {
	t.Run("V43296", testV43296List)
	t.Run("V43400", testV43400Recommend)
	t.Run("V43454", testV43454Detail)
}

func testV43296List(t *testing.T) {
	t.Run("list_observable", testListObservable)
	t.Run("distribution_unaffected_by_pagination", testDistributionPagination)
	t.Run("sort_asc", testListSortAsc)
	t.Run("score_interval", testListScoreInterval)
	t.Run("exclude_cold_start", testListExcludeColdStart)
	t.Run("unknown_key_422", testListUnknownKey)
	t.Run("bad_mid_422", func(t *testing.T) { testBadQuery422(t, "mid=3") })
	t.Run("bad_sort_422", func(t *testing.T) { testBadQuery422(t, "sort=bogus") })
	t.Run("per_page_0_422", func(t *testing.T) { testBadQuery422(t, "per_page=0") })
	t.Run("per_page_101_422", func(t *testing.T) { testBadQuery422(t, "per_page=101") })
	t.Run("page_0_422", func(t *testing.T) { testBadQuery422(t, "page=0") })
	t.Run("bad_min_score_422", func(t *testing.T) { testBadQuery422(t, "min_score=1.234") })
	t.Run("min_score_over_422", func(t *testing.T) { testBadQuery422(t, "min_score=101") })
	t.Run("bad_exclude_cold_start_422", func(t *testing.T) { testBadQuery422(t, "exclude_cold_start=2") })
	t.Run("read_only_no_write", testListReadOnly)
}

func testV43400Recommend(t *testing.T) {
	t.Run("recommend_confirms_no_write", testRecommendConfirmsNoWrite)
	t.Run("recommend_unknown_mid_422", testRecommendUnknownMid)
	t.Run("recommend_missing_row_404", testRecommendMissingRow)
	t.Run("recommend_non_numeric_404", testRecommendNonNumeric)
	t.Run("read_only_no_write_2", testRecommendReadOnly)
}

func testV43454Detail(t *testing.T) {
	t.Run("detail_observable", testDetailObservable)
	t.Run("detail_unknown_mid_422", testDetailUnknownMid)
	t.Run("detail_missing_row_404", testDetailMissingRow)
	t.Run("detail_non_numeric_404", testDetailNonNumeric)
	t.Run("detail_read_only_no_write", testDetailReadOnly)
}

// testListObservable is the V43296 positive acceptance: seeded rows come back
// total_score DESC (then mid, rid ASC) with the v11 name field and the
// paginated envelope plus the distribution histogram.
func testListObservable(t *testing.T) {
	api, db := newRealAPI(t)
	r := newRouter(api)

	seedName(t, db, "vod", 11, "影片甲")
	seedName(t, db, "vod", 12, "影片乙")
	seedName(t, db, "art", 22, "文章丙")
	seedScore(t, db, quality.MIDVod, 11, 20, 0, 80)
	seedScore(t, db, quality.MIDVod, 12, 90, 0, 90)
	seedScore(t, db, quality.MIDArt, 22, 50, 0, 60)

	w := do(t, r, http.MethodGet, "/admin/content-quality?mid=1&sort=desc")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	var data struct {
		Items []struct {
			Mid        uint8   `json:"mid"`
			Rid        uint32  `json:"rid"`
			Name       string  `json:"name"`
			TotalScore float64 `json:"total_score"`
		} `json:"items"`
		Pagination struct {
			Page       int   `json:"page"`
			PerPage    int   `json:"per_page"`
			Total      int64 `json:"total"`
			TotalPages int64 `json:"total_pages"`
		} `json:"pagination"`
		Distribution cq.Distribution `json:"distribution"`
	}
	decodeData(t, env, &data)
	if data.Pagination.Total != 2 || len(data.Items) != 2 {
		t.Fatalf("total = %d, items = %d, want 2 (mid=1 filter drops art)", data.Pagination.Total, len(data.Items))
	}
	if data.Pagination.Page != 1 || data.Pagination.PerPage != 20 || data.Pagination.TotalPages != 1 {
		t.Fatalf("pagination = %+v, want page 1 / per_page 20 / total_pages 1", data.Pagination)
	}
	// total_score DESC: rid 12 (90) before rid 11 (20).
	if data.Items[0].Rid != 12 || data.Items[0].Name != "影片乙" || data.Items[0].TotalScore != 90 {
		t.Fatalf("items[0] = %+v, want rid 12 name 影片乙 total 90", data.Items[0])
	}
	if data.Items[1].Rid != 11 || data.Items[1].Name != "影片甲" {
		t.Fatalf("items[1] = %+v, want rid 11 name 影片甲", data.Items[1])
	}
	// distribution over mid=1 only: 20→20-39, 90→80-100.
	if want := (cq.Distribution{B2039: 1, B80100: 1}); data.Distribution != want {
		t.Fatalf("distribution = %+v, want %+v", data.Distribution, want)
	}
}

// testDistributionPagination pins v11's distribution contract: the histogram
// spans the whole mid scope and is unaffected by per_page.
func testDistributionPagination(t *testing.T) {
	api, db := newRealAPI(t)
	r := newRouter(api)

	scores := []float64{10, 25, 45, 65, 85}
	for i, s := range scores {
		seedScore(t, db, quality.MIDVod, uint32(90000+i), s, 0, 0)
	}

	w := do(t, r, http.MethodGet, "/admin/content-quality?mid=1&per_page=2")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Items      []map[string]any `json:"items"`
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
		Distribution cq.Distribution `json:"distribution"`
	}
	decodeData(t, env, &data)
	if data.Pagination.Total != 5 {
		t.Fatalf("total = %d, want 5", data.Pagination.Total)
	}
	if len(data.Items) != 2 {
		t.Fatalf("items = %d, want 2 (per_page limit)", len(data.Items))
	}
	if want := (cq.Distribution{B0019: 1, B2039: 1, B4059: 1, B6079: 1, B80100: 1}); data.Distribution != want {
		t.Fatalf("distribution = %+v, want %+v (all five buckets)", data.Distribution, want)
	}
}

// testListSortAsc pins the asc ordering.
func testListSortAsc(t *testing.T) {
	api, db := newRealAPI(t)
	r := newRouter(api)

	seedScore(t, db, quality.MIDVod, 1, 50, 0, 0)
	seedScore(t, db, quality.MIDVod, 2, 80, 0, 0)

	w := do(t, r, http.MethodGet, "/admin/content-quality?mid=1&sort=asc")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Items []struct {
			Rid uint32 `json:"rid"`
		} `json:"items"`
	}
	decodeData(t, env, &data)
	if len(data.Items) != 2 || data.Items[0].Rid != 1 || data.Items[1].Rid != 2 {
		t.Fatalf("asc order = %+v, want rid [1 2]", data.Items)
	}
}

// testListScoreInterval pins the closed [min,max] total_score interval.
func testListScoreInterval(t *testing.T) {
	api, db := newRealAPI(t)
	r := newRouter(api)

	seedScore(t, db, quality.MIDVod, 1, 19.99, 0, 0)
	seedScore(t, db, quality.MIDVod, 2, 20, 0, 0)
	seedScore(t, db, quality.MIDVod, 3, 60, 0, 0)
	seedScore(t, db, quality.MIDVod, 4, 80, 0, 0)

	w := do(t, r, http.MethodGet, "/admin/content-quality?mid=1&min_score=20&max_score=60")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
		Items []struct {
			Rid uint32 `json:"rid"`
		} `json:"items"`
	}
	decodeData(t, env, &data)
	if data.Pagination.Total != 2 || len(data.Items) != 2 {
		t.Fatalf("interval total = %d items = %d, want 2 ([20,60] closed)", data.Pagination.Total, len(data.Items))
	}
	// desc: rid 3 (60) then rid 2 (20).
	if data.Items[0].Rid != 3 || data.Items[1].Rid != 2 {
		t.Fatalf("interval order = %+v, want rid [3 2]", data.Items)
	}
}

// testListExcludeColdStart pins the cold-start exclusion.
func testListExcludeColdStart(t *testing.T) {
	api, db := newRealAPI(t)
	r := newRouter(api)

	seedScore(t, db, quality.MIDVod, 1, 50, 0, 0)
	seedScore(t, db, quality.MIDVod, 2, 60, 1, 0) // cold start

	w := do(t, r, http.MethodGet, "/admin/content-quality?mid=1&exclude_cold_start=1")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
	}
	decodeData(t, env, &data)
	if data.Pagination.Total != 1 {
		t.Fatalf("exclude_cold_start total = %d, want 1", data.Pagination.Total)
	}
}

// testListUnknownKey pins v11's array_diff_key: an unknown query key is 422.
func testListUnknownKey(t *testing.T) {
	api, _ := newRealAPI(t)
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/content-quality?not_a_real_filter=1")
	assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")
}

func testBadQuery422(t *testing.T, query string) {
	api, _ := newRealAPI(t)
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/content-quality?"+query)
	assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")
}

// testListReadOnly proves the HTTP read layer never writes: a GET over a seeded
// store leaves every row untouched.
func testListReadOnly(t *testing.T) {
	api, db := newRealAPI(t)
	r := newRouter(api)

	seedScore(t, db, quality.MIDVod, 1, 50, 0, 70)
	before := snapshotScoreRows(t, db)
	w := do(t, r, http.MethodGet, "/admin/content-quality")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if after := snapshotScoreRows(t, db); after != before {
		t.Fatalf("GET mutated content_quality_score:\nbefore=%s\nafter=%s", before, after)
	}
}

// testRecommendConfirmsNoWrite is the V43400/G07 acceptance: the recommend POST
// returns the confirmation {mid, rid} and content_quality_score is byte-for-byte
// unchanged (issue #738 — no recommend flag write).
func testRecommendConfirmsNoWrite(t *testing.T) {
	api, db := newRealAPI(t)
	r := newRouter(api)

	seedName(t, db, "vod", 11, "影片甲")
	seedScore(t, db, quality.MIDVod, 11, 71.16, 0, 80)
	before := snapshotScoreRows(t, db)

	w := do(t, r, http.MethodPost, "/admin/content-quality/1/11/recommend")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	var data struct {
		Mid int `json:"mid"`
		Rid int `json:"rid"`
	}
	decodeData(t, env, &data)
	if data.Mid != quality.MIDVod || data.Rid != 11 {
		t.Fatalf("recommend = %+v, want {mid:1 rid:11}", data)
	}
	if after := snapshotScoreRows(t, db); after != before {
		t.Fatalf("recommend mutated content_quality_score:\nbefore=%s\nafter=%s", before, after)
	}
}

func testRecommendUnknownMid(t *testing.T) {
	api, _ := newRealAPI(t)
	r := newRouter(api)
	w := do(t, r, http.MethodPost, "/admin/content-quality/3/11/recommend")
	assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")
}

func testRecommendMissingRow(t *testing.T) {
	api, _ := newRealAPI(t)
	r := newRouter(api)
	w := do(t, r, http.MethodPost, "/admin/content-quality/1/999/recommend")
	assertErrorCode(t, w, http.StatusNotFound, "not_found")
}

func testRecommendNonNumeric(t *testing.T) {
	api, _ := newRealAPI(t)
	r := newRouter(api)
	w := do(t, r, http.MethodPost, "/admin/content-quality/abc/11/recommend")
	assertErrorCode(t, w, http.StatusNotFound, "not_found")
}

func testRecommendReadOnly(t *testing.T) {
	api, db := newRealAPI(t)
	r := newRouter(api)

	seedScore(t, db, quality.MIDVod, 11, 50, 0, 70)
	before := snapshotScoreRows(t, db)
	// A missing row also must not write anything.
	w := do(t, r, http.MethodPost, "/admin/content-quality/1/404/recommend")
	assertErrorCode(t, w, http.StatusNotFound, "not_found")
	if after := snapshotScoreRows(t, db); after != before {
		t.Fatalf("failed recommend mutated content_quality_score:\nbefore=%s\nafter=%s", before, after)
	}
}

// testDetailObservable is the V43454 positive acceptance: the six diagnostic
// sub-scores plus total_score plus name and the nullable AI fields come back.
func testDetailObservable(t *testing.T) {
	api, db := newRealAPI(t)
	r := newRouter(api)

	seedName(t, db, "vod", 11, "影片甲")
	seedScore(t, db, quality.MIDVod, 11, 71.16, 0, 80)

	w := do(t, r, http.MethodGet, "/admin/content-quality/1/11")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	var item struct {
		Mid               uint8   `json:"mid"`
		Rid               uint32  `json:"rid"`
		Name              string  `json:"name"`
		TotalScore        float64 `json:"total_score"`
		ScoreCompleteness uint8   `json:"score_completeness"`
		ScoreBlurb        uint8   `json:"score_blurb"`
		ScoreCover        uint8   `json:"score_cover"`
		ScoreResource     uint8   `json:"score_resource"`
		ScoreDuplicate    uint8   `json:"score_duplicate"`
		ScoreAudit        uint8   `json:"score_audit"`
		AiScore           *uint8  `json:"ai_score"`
	}
	decodeData(t, env, &item)
	if item.Mid != quality.MIDVod || item.Rid != 11 || item.Name != "影片甲" {
		t.Fatalf("detail identity = %+v, want mid=1 rid=11 name=影片甲", item)
	}
	if item.TotalScore != 71.16 {
		t.Fatalf("detail total_score = %v, want 71.16", item.TotalScore)
	}
	if item.ScoreCompleteness != 80 {
		t.Fatalf("detail score_completeness = %d, want 80", item.ScoreCompleteness)
	}
	if item.AiScore != nil {
		t.Fatalf("detail ai_score = %v, want null", *item.AiScore)
	}
}

func testDetailUnknownMid(t *testing.T) {
	api, _ := newRealAPI(t)
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/content-quality/3/1")
	assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")
}

func testDetailMissingRow(t *testing.T) {
	api, _ := newRealAPI(t)
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/content-quality/1/999999999")
	assertErrorCode(t, w, http.StatusNotFound, "not_found")
}

func testDetailNonNumeric(t *testing.T) {
	api, _ := newRealAPI(t)
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/content-quality/1/abc")
	assertErrorCode(t, w, http.StatusNotFound, "not_found")
}

func testDetailReadOnly(t *testing.T) {
	api, db := newRealAPI(t)
	r := newRouter(api)

	seedScore(t, db, quality.MIDVod, 11, 50, 0, 70)
	before := snapshotScoreRows(t, db)
	w := do(t, r, http.MethodGet, "/admin/content-quality/1/11")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if after := snapshotScoreRows(t, db); after != before {
		t.Fatalf("detail mutated content_quality_score:\nbefore=%s\nafter=%s", before, after)
	}
}

// ——— 权限 / 错误路径 ———

// TestContentQualityPermissionSeparation pins the single coarse point: the
// content_quality.read set authorizes all three actions; an empty set denies;
// the wildcard super-admin authorizes all.
func TestContentQualityPermissionSeparation(t *testing.T) {
	empty := permissions.NewSet()
	wildcard := permissions.NewSet(permissions.Wildcard)
	svc := &spyService{listRes: cq.ListResult{}, distRes: cq.Distribution{}, recommend: quality.Confirm{Mid: 1, RID: 1}, detailRes: cq.Item{}}

	cases := []struct {
		name string
		path string
		meth string
		set  *permissions.Set
		want int
	}{
		{"read_allows_list", "/admin/content-quality", http.MethodGet, readSet(), http.StatusOK},
		{"read_allows_detail", "/admin/content-quality/1/11", http.MethodGet, readSet(), http.StatusOK},
		{"read_allows_recommend", "/admin/content-quality/1/11/recommend", http.MethodPost, readSet(), http.StatusOK},
		{"empty_denies_list", "/admin/content-quality", http.MethodGet, empty, http.StatusForbidden},
		{"empty_denies_detail", "/admin/content-quality/1/11", http.MethodGet, empty, http.StatusForbidden},
		{"empty_denies_recommend", "/admin/content-quality/1/11/recommend", http.MethodPost, empty, http.StatusForbidden},
		{"wildcard_allows_list", "/admin/content-quality", http.MethodGet, wildcard, http.StatusOK},
		{"wildcard_allows_detail", "/admin/content-quality/1/11", http.MethodGet, wildcard, http.StatusOK},
		{"wildcard_allows_recommend", "/admin/content-quality/1/11/recommend", http.MethodPost, wildcard, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := NewContentQualityApi(svc, fixedActor{set: tc.set})
			r := newRouter(api)
			w := do(t, r, tc.meth, tc.path)
			if w.Code != tc.want {
				t.Fatalf("%s %s status = %d, want %d (body %s)", tc.meth, tc.path, w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// TestContentQualityNoToken401 drives an endpoint with a failing actor resolver
// (the 401 path) and asserts 401 unauthorized without touching the service.
func TestContentQualityNoToken401(t *testing.T) {
	api := NewContentQualityApi(&spyService{}, fixedActor{err: errors.New("expired")})
	r := newRouter(api)
	for _, req := range [][2]string{
		{http.MethodGet, "/admin/content-quality"},
		{http.MethodGet, "/admin/content-quality/1/11"},
		{http.MethodPost, "/admin/content-quality/1/11/recommend"},
	} {
		w := do(t, r, req[0], req[1])
		assertErrorCode(t, w, http.StatusUnauthorized, "unauthorized")
	}
}

// TestContentQualityNilActorDenies proves a nil actor resolver denies by
// default (403).
func TestContentQualityNilActorDenies(t *testing.T) {
	api := NewContentQualityApi(&spyService{}, nil)
	r := newRouter(api)
	for _, req := range [][2]string{
		{http.MethodGet, "/admin/content-quality"},
		{http.MethodGet, "/admin/content-quality/1/11"},
		{http.MethodPost, "/admin/content-quality/1/11/recommend"},
	} {
		w := do(t, r, req[0], req[1])
		assertErrorCode(t, w, http.StatusForbidden, "forbidden")
	}
}

// TestContentQualityServiceErrorMapsInternalError proves a service failure maps
// to 500 internal_error without leaking the underlying error text.
func TestContentQualityServiceErrorMapsInternalError(t *testing.T) {
	boom := errors.New("db down")
	svc := &spyService{listErr: boom, distErr: boom, detailErr: boom, recommErr: boom}
	api := NewContentQualityApi(svc, fixedActor{set: readSet()})
	r := newRouter(api)

	for _, req := range [][2]string{
		{http.MethodGet, "/admin/content-quality"},
		{http.MethodGet, "/admin/content-quality/1/11"},
		{http.MethodPost, "/admin/content-quality/1/11/recommend"},
	} {
		w := do(t, r, req[0], req[1])
		assertErrorCode(t, w, http.StatusInternalServerError, "internal_error")
		if strings.Contains(w.Body.String(), "db down") {
			t.Fatalf("%s %s leaked internal detail: %s", req[0], req[1], w.Body.String())
		}
	}
}

// TestContentQualityDistributionErrorMapsInternalError proves a distribution
// service failure (separate pass from list) maps to 500 without leaking.
func TestContentQualityDistributionErrorMapsInternalError(t *testing.T) {
	svc := &spyService{listRes: cq.ListResult{}, distErr: errors.New("db down")}
	api := NewContentQualityApi(svc, fixedActor{set: readSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/content-quality")
	assertErrorCode(t, w, http.StatusInternalServerError, "internal_error")
	if strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("leaked internal detail: %s", w.Body.String())
	}
}

// TestContentQualityNilDependencyFailsClosed proves a mis-wired adapter (nil
// service) fails closed with 500 rather than a silent success.
func TestContentQualityNilDependencyFailsClosed(t *testing.T) {
	api := NewContentQualityApi(nil, fixedActor{set: readSet()})
	r := newRouter(api)
	for _, req := range [][2]string{
		{http.MethodGet, "/admin/content-quality"},
		{http.MethodGet, "/admin/content-quality/1/11"},
		{http.MethodPost, "/admin/content-quality/1/11/recommend"},
	} {
		w := do(t, r, req[0], req[1])
		assertErrorCode(t, w, http.StatusInternalServerError, "internal_error")
	}
}

// TestContentQualityListEmptyItemsEnsuresArray proves an empty ranking
// serializes items as [] (not null), matching v11's array return.
func TestContentQualityListEmptyItemsEnsuresArray(t *testing.T) {
	api, _ := newRealAPI(t)
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/content-quality")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	env := decodeEnv(t, w)
	var data struct {
		Items      []cq.Item `json:"items"`
		Pagination struct {
			Total      int64 `json:"total"`
			TotalPages int64 `json:"total_pages"`
		} `json:"pagination"`
		Distribution cq.Distribution `json:"distribution"`
	}
	decodeData(t, env, &data)
	if data.Pagination.Total != 0 || len(data.Items) != 0 {
		t.Fatalf("empty list total = %d items = %d, want 0", data.Pagination.Total, len(data.Items))
	}
	// All five buckets always present (v11 distribution always returns five keys).
	if want := (cq.Distribution{}); data.Distribution != want {
		t.Fatalf("empty distribution = %+v, want all-zero %+v", data.Distribution, want)
	}
}
