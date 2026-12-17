package live

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/category"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channelwrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/counter"
	livegorm "github.com/flipped-aurora/gin-vue-admin/server/service/live/gorm"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/hits"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/public"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/publiccategory"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ==================================================================
// Fixture: real live services + livegorm store over isolated SQLite.
// ==================================================================

type fixture struct {
	db        *gorm.DB
	write     *channelwrite.Service
	cat       *category.Service
	pub       *public.Service
	pubcat    *publiccategory.Service
	counter   *counter.Service
	reader    *GormChannelReader
	catReader *GormCategoryReader
	adminAPI  *AdminApi
	publicAPI *PublicApi
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	now := time.Date(2024, time.June, 5, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	dsn := filepath.Join(t.TempDir(), "live_api.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	if err := livegorm.Migrate(db); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}

	write := channelwrite.New(livegorm.NewChannelWriteStore(db), nil, nil, nil)
	cat := category.New(livegorm.NewCategoryStore(db), nil)
	pub := public.New(livegorm.NewPublicStore(db))
	pubcat := publiccategory.New(publiccategory.NewGormStore(db), nil)

	vis := visibility.New(livegorm.NewVisibilityStore(db))
	hitsSvc := hits.New(livegorm.NewHitsStore(db))
	buffer := counter.NewMemoryBuffer()
	cache := counter.NewMemoryCache(nowFn)
	flusher := counter.NewSQLFlusher(db, nowFn)
	counterSvc := counter.New(vis, hitsSvc, buffer, cache, flusher, counter.WithClock(nowFn))

	return &fixture{
		db:        db,
		write:     write,
		cat:       cat,
		pub:       pub,
		pubcat:    pubcat,
		counter:   counterSvc,
		reader:    NewGormChannelReader(db),
		catReader: NewGormCategoryReader(db),
	}
}

// withAdmin wires the AdminApi with a full-access (wildcard) actor and returns
// a gin engine with both admin route families mounted under /admin.
func (f *fixture) withAdmin(actor ActorResolver) *gin.Engine {
	if actor == nil {
		actor = staticActor{set: permissions.NewSet(permissions.Wildcard)}
	}
	f.adminAPI = NewAdminApi(f.write, f.cat, f.reader, f.catReader, actor)
	r := gin.New()
	g := r.Group("/admin")
	InitAdminLiveRouter(g, f.adminAPI)
	InitAdminLiveCategoryRouter(g, f.adminAPI)
	return r
}

// withPublic wires the PublicApi and mounts the public route family under /api.
func (f *fixture) withPublic() *gin.Engine {
	f.publicAPI = NewPublicApi(f.pub, f.pubcat, f.counter)
	r := gin.New()
	g := r.Group("/api")
	InitPublicRouter(g, f.publicAPI)
	return r
}

// staticActor is a synthetic ActorResolver with a fixed permission set/error.
type staticActor struct {
	set *permissions.Set
	err error
}

func (a staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	if a.err != nil {
		return 0, nil, a.err
	}
	return 1, a.set, nil
}

// ==================================================================
// Request helpers.
// ==================================================================

func doReq(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd *strings.Reader
	if body == "" {
		rd = strings.NewReader("")
	} else {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// adminErr decodes the GVA code/data/msg error envelope and returns
// (httpStatus, machineCode).
func adminErr(t *testing.T, w *httptest.ResponseRecorder) (int, string) {
	t.Helper()
	var body struct {
		Code int `json:"code"`
		Data struct {
			Error string `json:"error"`
		} `json:"data"`
		Msg string `json:"msg"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode admin envelope %q: %v", w.Body.String(), err)
	}
	return w.Code, body.Data.Error
}

// adminData decodes the GVA code/data/msg success envelope's data object.
func adminData(t *testing.T, w *httptest.ResponseRecorder) map[string]json.RawMessage {
	t.Helper()
	var body struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode admin body %q: %v", w.Body.String(), err)
	}
	if body.Code != 0 {
		t.Fatalf("admin code = %d, want 0 (body %s)", body.Code, w.Body.String())
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(body.Data, &data); err != nil {
		t.Fatalf("decode admin data %q: %v", body.Data, err)
	}
	return data
}

// publicErr decodes the v11 front-end error envelope and returns
// (httpStatus, machineCode).
func publicErr(t *testing.T, w *httptest.ResponseRecorder) (int, string) {
	t.Helper()
	var body struct {
		Status  string `json:"status"`
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode public envelope %q: %v", w.Body.String(), err)
	}
	return w.Code, body.Error
}

// publicData decodes the v11 front-end success envelope's data object.
func publicData(t *testing.T, w *httptest.ResponseRecorder) map[string]json.RawMessage {
	t.Helper()
	var body struct {
		Status string          `json:"status"`
		Data   json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode public body %q: %v", w.Body.String(), err)
	}
	if body.Status != "ok" {
		t.Fatalf("status = %q, want ok (body %s)", body.Status, w.Body.String())
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(body.Data, &data); err != nil {
		t.Fatalf("decode public data %q: %v", body.Data, err)
	}
	return data
}

func keysOf(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func assertKeys(t *testing.T, got map[string]json.RawMessage, want []string, label string) {
	t.Helper()
	wantSet := make(map[string]bool, len(want))
	for _, k := range want {
		wantSet[k] = true
	}
	gotSet := make(map[string]bool, len(got))
	for k := range got {
		gotSet[k] = true
	}
	for _, k := range want {
		if !gotSet[k] {
			t.Fatalf("%s: missing key %q (have %v)", label, k, keysOf(got))
		}
	}
	for k := range got {
		if !wantSet[k] {
			t.Fatalf("%s: unexpected key %q (want %v)", label, k, want)
		}
	}
}

func (f *fixture) seedCategory(t *testing.T, id uint32, name string, status uint8) {
	t.Helper()
	if err := f.db.Exec(`INSERT INTO live_category (id, name, en, pic, sort, status) VALUES (?, ?, '', '', 0, ?)`, id, name, status).Error; err != nil {
		t.Fatalf("seed category %d: %v", id, err)
	}
}

func countRows(t *testing.T, db *gorm.DB, table string, cond string, args ...any) int64 {
	t.Helper()
	var n int64
	q := db.Table(table)
	if cond != "" {
		q = q.Where(cond, args...)
	}
	if err := q.Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// createLive posts a channel and returns its assigned id.
func createLive(t *testing.T, r *gin.Engine, body string) uint32 {
	t.Helper()
	w := doReq(t, r, http.MethodPost, "/admin/lives", body)
	if w.Code != http.StatusOK {
		t.Fatalf("create live = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var created struct {
		Data struct {
			ID uint32 `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	return created.Data.ID
}

// ==================================================================
// TestD13 — HTTP adapter acceptance (G01/G02/G03/G05/G06 + A1/A2/A3/A4 + 契约).
// ==================================================================
func TestD13(t *testing.T) {
	t.Run("G01", func(t *testing.T) {
		t.Run("no_token_401", TestG01NoToken401)
		t.Run("create_without_read_403", TestG01CreateWithoutRead403)
	})
	t.Run("G02", func(t *testing.T) {
		t.Run("validation_rejections_422", TestG02ValidationRejections422)
	})
	t.Run("G03", func(t *testing.T) {
		t.Run("preserve_gap_and_clear_urls", TestG03PreserveGapAndClearURLs)
	})
	t.Run("G05", func(t *testing.T) {
		t.Run("delete_cascade_and_category_migration", TestG05DeleteCascadeAndCategoryMigration)
	})
	t.Run("G06", func(t *testing.T) {
		t.Run("public_detail_contract_and_404", TestG06PublicDetailContractAnd404)
	})
	t.Run("A1", func(t *testing.T) {
		t.Run("admin_category_crud", TestA1AdminCategoryCRUD)
	})
	t.Run("A2", func(t *testing.T) {
		t.Run("admin_channel_batch", TestA2AdminChannelBatch)
	})
	t.Run("A3", func(t *testing.T) {
		t.Run("public_list_and_categories", TestA3PublicListAndCategories)
	})
	t.Run("A4", func(t *testing.T) {
		t.Run("hit_counts_and_404", TestA4HitCountsAnd404)
	})
	t.Run("filter", func(t *testing.T) {
		t.Run("admin_list_filter", TestAdminListFilter)
	})
	t.Run("contract", func(t *testing.T) {
		t.Run("admin_live_full_keys", TestContractAdminLiveFullKeys)
		t.Run("admin_list_item_keys", TestContractAdminListItemKeys)
		t.Run("admin_category_full_keys", TestContractAdminCategoryFullKeys)
	})
}

// TestG01NoToken401 asserts GET /admin/lives without a token (resolver error)
// → 401 unauthorized, and never reaches the store.
func TestG01NoToken401(t *testing.T) {
	f := newFixture(t)
	r := f.withAdmin(staticActor{err: errors.New("missing token")})
	w := doReq(t, r, http.MethodGet, "/admin/lives", "")
	if code, machine := adminErr(t, w); code != http.StatusUnauthorized || machine != "unauthorized" {
		t.Fatalf("GET /admin/lives no token = (%d, %q), want (401, unauthorized)", code, machine)
	}
}

// TestG01CreateWithoutRead403 asserts a role holding live.create but not
// live.read is denied GET /admin/lives with 403 (the coarse point check runs
// before any query), while its live.create grant still authorizes POST.
func TestG01CreateWithoutRead403(t *testing.T) {
	f := newFixture(t)
	actor := staticActor{set: permissions.NewSet(liveCreateAction)}
	r := f.withAdmin(actor)
	f.seedCategory(t, 1, "央视", 1)

	w := doReq(t, r, http.MethodGet, "/admin/lives", "")
	if code, machine := adminErr(t, w); code != http.StatusForbidden || machine != "forbidden" {
		t.Fatalf("GET /admin/lives (no live.read) = (%d, %q), want (403, forbidden)", code, machine)
	}

	// The same actor still holds live.create: POST succeeds.
	w = doReq(t, r, http.MethodPost, "/admin/lives", `{"cate_id":1,"name":"CCTV-1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /admin/lives (live.create) = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
}

// TestG02ValidationRejections422 asserts the admin channel write maps service
// validation failures to 422, and that a valid payload with three sort-less
// urls gets [1,2,3].
func TestG02ValidationRejections422(t *testing.T) {
	f := newFixture(t)
	r := f.withAdmin(nil)
	f.seedCategory(t, 1, "央视", 1)

	// 未命中（UPDATE 目标不存在）→ 404，且非数字 id 不匹配 \d+ 路由 → 404。
	w := doReq(t, r, http.MethodPut, "/admin/lives/999999", `{"cate_id":1,"name":"x"}`)
	if code, machine := adminErr(t, w); code != http.StatusNotFound || machine != "not_found" {
		t.Fatalf("PUT missing id = (%d, %q), want (404, not_found)", code, machine)
	}
	w = doReq(t, r, http.MethodGet, "/admin/lives/abc", "")
	if code, machine := adminErr(t, w); code != http.StatusNotFound || machine != "not_found" {
		t.Fatalf("GET non-numeric id = (%d, %q), want (404, not_found)", code, machine)
	}

	cases := []string{
		`{"name":"CCTV-1"}`,                  // 缺 cate_id
		`{"cate_id":999999,"name":"CCTV-1"}`, // cate_id 不存在
		`{"cate_id":1,"name":"  "}`,          // name 空白
		`{"cate_id":1,"name":"CCTV-1","urls":[{"quality":"高清","protocol":"dash","url":"https://x/a.m3u8"}]}`,                                                                            // 脏协议
		`{"cate_id":1,"name":"CCTV-1","urls":[{"quality":"高清","protocol":"hls","url":"javascript:1"}]}`,                                                                                 // 脏 scheme
		`{"cate_id":1,"name":"CCTV-1","urls":[{"sort":1,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"},{"sort":1,"quality":"标清","protocol":"flv","url":"https://x/b.flv"}]}`, // sort 重复
		`{"cate_id":1,"name":"CCTV-1","urls":[{"sort":0,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"}]}`,                                                                    // sort=0
		`{"cate_id":1,"name":"CCTV-1","urls":[{"sort":256,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"}]}`,                                                                  // sort=256
		`{"cate_id":1,"name":"CCTV-1","hits":1}`, // 未知顶层键
	}
	for i, body := range cases {
		w := doReq(t, r, http.MethodPost, "/admin/lives", body)
		if code, machine := adminErr(t, w); code != http.StatusUnprocessableEntity || machine != "validation_failed" {
			t.Fatalf("case %d (%s) = (%d, %q), want (422, validation_failed)", i, body, code, machine)
		}
	}

	// 51 urls → 422.
	var urls []string
	for i := 0; i < 51; i++ {
		urls = append(urls, fmt.Sprintf(`{"quality":"高清","protocol":"hls","url":"https://x/%d.m3u8"}`, i))
	}
	w = doReq(t, r, http.MethodPost, "/admin/lives", `{"cate_id":1,"name":"CCTV-1","urls":[`+strings.Join(urls, ",")+`]}`)
	if code, machine := adminErr(t, w); code != http.StatusUnprocessableEntity || machine != "validation_failed" {
		t.Fatalf("51 urls = (%d, %q), want (422, validation_failed)", code, machine)
	}

	// 正例：三条全缺省 sort → [1,2,3]。
	w = doReq(t, r, http.MethodPost, "/admin/lives", `{"cate_id":1,"name":"CCTV-1","urls":[
		{"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"},
		{"quality":"标清","protocol":"flv","url":"https://x/b.flv"},
		{"quality":"流畅","protocol":"rtmp","url":"rtmp://x/c"}
	]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("3 sort-less urls = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var created struct {
		Data struct {
			URLs []struct {
				Sort int `json:"sort"`
			} `json:"urls"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create body: %v", err)
	}
	if len(created.Data.URLs) != 3 || created.Data.URLs[0].Sort != 1 || created.Data.URLs[1].Sort != 2 || created.Data.URLs[2].Sort != 3 {
		t.Fatalf("sorts = %+v, want [1 2 3]", created.Data.URLs)
	}
}

// TestG03PreserveGapAndClearURLs asserts the (1,3,7) gap survives a read→PUT
// round-trip and that a PUT without the urls key clears the rows.
func TestG03PreserveGapAndClearURLs(t *testing.T) {
	f := newFixture(t)
	r := f.withAdmin(nil)
	f.seedCategory(t, 1, "央视", 1)

	id := createLive(t, r, `{"cate_id":1,"name":"CCTV-1","urls":[
		{"sort":1,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"},
		{"sort":3,"quality":"标清","protocol":"flv","url":"https://x/b.flv"},
		{"sort":7,"quality":"流畅","protocol":"rtmp","url":"rtmp://x/c"}
	]}`)

	w := doReq(t, r, http.MethodGet, "/admin/lives/"+strconv.Itoa(int(id)), "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET detail = %d, want 200", w.Code)
	}
	var detail struct {
		Data struct {
			URLs []struct {
				Sort int `json:"sort"`
			} `json:"urls"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if len(detail.Data.URLs) != 3 || detail.Data.URLs[0].Sort != 1 || detail.Data.URLs[1].Sort != 3 || detail.Data.URLs[2].Sort != 7 {
		t.Fatalf("detail sorts = %+v, want [1 3 7]", detail.Data.URLs)
	}

	// PUT the same urls back → preserved.
	put := doReq(t, r, http.MethodPut, "/admin/lives/"+strconv.Itoa(int(id)), `{"cate_id":1,"name":"CCTV-1","urls":[
		{"sort":1,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"},
		{"sort":3,"quality":"标清","protocol":"flv","url":"https://x/b.flv"},
		{"sort":7,"quality":"流畅","protocol":"rtmp","url":"rtmp://x/c"}
	]}`)
	if put.Code != http.StatusOK {
		t.Fatalf("PUT = %d, want 200", put.Code)
	}

	// PUT without urls → cleared.
	put2 := doReq(t, r, http.MethodPut, "/admin/lives/"+strconv.Itoa(int(id)), `{"cate_id":1,"name":"CCTV-1"}`)
	if put2.Code != http.StatusOK {
		t.Fatalf("PUT no urls = %d, want 200", put2.Code)
	}
	if n := countRows(t, f.db, "live_url", "live_id = ?", id); n != 0 {
		t.Fatalf("live_url rows after clear = %d, want 0", n)
	}
}

// TestG05DeleteCascadeAndCategoryMigration asserts DELETE /admin/lives cascades
// live_url/live_i18n and DELETE /admin/live-categories/:id moves channels to
// cate_id=0 with a moved count.
func TestG05DeleteCascadeAndCategoryMigration(t *testing.T) {
	f := newFixture(t)
	r := f.withAdmin(nil)
	f.seedCategory(t, 10, "央视", 1)

	id := createLive(t, r, `{"cate_id":10,"name":"CCTV-1","urls":[
		{"sort":1,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"}
	],"i18n":{"en":{"name":"CCTV-1 EN","sub":"s","blurb":"b","content":"<p>en</p>"}}}`)

	// DELETE {ids:[id, 999999]} → deleted=1, cascade live_url/live_i18n.
	w := doReq(t, r, http.MethodDelete, "/admin/lives", fmt.Sprintf(`{"ids":[%d,999999]}`, id))
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var del struct {
		Data struct {
			Deleted int `json:"deleted"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &del); err != nil {
		t.Fatalf("decode delete: %v", err)
	}
	if del.Data.Deleted != 1 {
		t.Fatalf("deleted = %d, want 1", del.Data.Deleted)
	}
	if n := countRows(t, f.db, "live", ""); n != 0 {
		t.Fatalf("live rows = %d, want 0", n)
	}
	if n := countRows(t, f.db, "live_url", ""); n != 0 {
		t.Fatalf("live_url rows = %d, want 0", n)
	}
	if n := countRows(t, f.db, "live_i18n", ""); n != 0 {
		t.Fatalf("live_i18n rows = %d, want 0", n)
	}

	// Category migration: two channels under category 11, delete → moved=2.
	f.seedCategory(t, 11, "卫视", 1)
	createLive(t, r, `{"cate_id":11,"name":"WS-1"}`)
	createLive(t, r, `{"cate_id":11,"name":"WS-2"}`)

	w = doReq(t, r, http.MethodDelete, "/admin/live-categories/11", "")
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE category = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var moved struct {
		Data struct {
			Moved int `json:"moved"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &moved); err != nil {
		t.Fatalf("decode moved: %v", err)
	}
	if moved.Data.Moved != 2 {
		t.Fatalf("moved = %d, want 2", moved.Data.Moved)
	}
	if n := countRows(t, f.db, "live", "cate_id = ?", 11); n != 0 {
		t.Fatalf("channels still under category 11 = %d, want 0", n)
	}
}

// TestG06PublicDetailContractAnd404 asserts GET /api/lives/:id returns the
// PublicLive schema (exact keys) for a status=1 channel and a single 404 for a
// disabled or missing channel.
func TestG06PublicDetailContractAnd404(t *testing.T) {
	f := newFixture(t)
	f.seedCategory(t, 1, "央视", 1)
	admin := f.withAdmin(nil)

	id := createLive(t, admin, `{"cate_id":1,"name":"CCTV-1","sub":"s","en":"cctv1","urls":[{"sort":1,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"}]}`)

	pub := f.withPublic()
	w := doReq(t, pub, http.MethodGet, "/api/lives/"+strconv.Itoa(int(id)), "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/lives/%d = %d, want 200 (body %s)", id, w.Code, w.Body.String())
	}
	data := publicData(t, w)
	wantKeys := []string{"id", "cate_id", "name", "sub", "en", "pic", "blurb", "hits", "hits_day", "hits_week", "hits_month", "updated_at", "content", "urls"}
	assertKeys(t, data, wantKeys, "PublicLive")

	// Disabled → 404.
	if err := f.db.Exec(`UPDATE live SET status = 0 WHERE id = ?`, id).Error; err != nil {
		t.Fatalf("disable: %v", err)
	}
	w = doReq(t, pub, http.MethodGet, "/api/lives/"+strconv.Itoa(int(id)), "")
	if code, machine := publicErr(t, w); code != http.StatusNotFound || machine != "not_found" {
		t.Fatalf("disabled detail = (%d, %q), want (404, not_found)", code, machine)
	}

	// Missing → 404.
	w = doReq(t, pub, http.MethodGet, "/api/lives/999999", "")
	if code, machine := publicErr(t, w); code != http.StatusNotFound || machine != "not_found" {
		t.Fatalf("missing detail = (%d, %q), want (404, not_found)", code, machine)
	}
}

// TestA1AdminCategoryCRUD exercises the five admin category endpoints and the
// full 8-key contract (created_at/updated_at present).
func TestA1AdminCategoryCRUD(t *testing.T) {
	f := newFixture(t)
	r := f.withAdmin(nil)

	w := doReq(t, r, http.MethodPost, "/admin/live-categories", `{"name":"央视","sort":5,"status":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create category = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	data := adminData(t, w)
	assertKeys(t, data, []string{"id", "name", "en", "pic", "sort", "status", "created_at", "updated_at"}, "LiveCategory")

	var created struct {
		ID   uint32 `json:"id"`
		Name string `json:"name"`
		Sort uint32 `json:"sort"`
	}
	if err := json.Unmarshal(mustMarshal(t, data), &created); err != nil {
		t.Fatalf("decode category: %v", err)
	}
	if created.ID == 0 || created.Name != "央视" || created.Sort != 5 {
		t.Fatalf("created = %+v", created)
	}
	id := created.ID

	// List.
	w = doReq(t, r, http.MethodGet, "/admin/live-categories", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list categories = %d", w.Code)
	}
	var list struct {
		Data struct {
			Items []map[string]json.RawMessage `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Data.Items) != 1 {
		t.Fatalf("category items = %d, want 1", len(list.Data.Items))
	}
	assertKeys(t, list.Data.Items[0], []string{"id", "name", "en", "pic", "sort", "status", "created_at", "updated_at"}, "LiveCategory list item")

	// Detail.
	w = doReq(t, r, http.MethodGet, "/admin/live-categories/"+strconv.Itoa(int(id)), "")
	if w.Code != http.StatusOK {
		t.Fatalf("detail category = %d", w.Code)
	}

	// Update.
	w = doReq(t, r, http.MethodPut, "/admin/live-categories/"+strconv.Itoa(int(id)), `{"status":0}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update category = %d", w.Code)
	}
	var updated struct {
		Data struct {
			Status uint8 `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode update: %v", err)
	}
	if updated.Data.Status != 0 {
		t.Fatalf("status = %d, want 0", updated.Data.Status)
	}

	// Unknown key → 422.
	w = doReq(t, r, http.MethodPost, "/admin/live-categories", `{"name":"x","pid":1}`)
	if code, machine := adminErr(t, w); code != http.StatusUnprocessableEntity || machine != "validation_failed" {
		t.Fatalf("category unknown key = (%d, %q), want (422, validation_failed)", code, machine)
	}

	// Missing detail → 404.
	w = doReq(t, r, http.MethodGet, "/admin/live-categories/999999", "")
	if code, machine := adminErr(t, w); code != http.StatusNotFound || machine != "not_found" {
		t.Fatalf("category missing = (%d, %q), want (404, not_found)", code, machine)
	}

	// Delete → moved=0.
	w = doReq(t, r, http.MethodDelete, "/admin/live-categories/"+strconv.Itoa(int(id)), "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete category = %d", w.Code)
	}
	if n := countRows(t, f.db, "live_category", ""); n != 0 {
		t.Fatalf("live_category rows = %d, want 0", n)
	}
}

// TestAdminListFilter exercises the GET /admin/lives filter (v11
// LiveListFilter): cate_id/status use the strict-uint rule (a leading zero is
// 422, unlike strconv.ParseUint), wd is trimmed/guarded and applied as a LIKE
// over name/sub/en, and any unknown query key is 422.
func TestAdminListFilter(t *testing.T) {
	f := newFixture(t)
	r := f.withAdmin(nil)
	f.seedCategory(t, 1, "央视", 1)
	createLive(t, r, `{"cate_id":1,"name":"CCTV-1","sub":"新闻","en":"cctv1"}`)
	createLive(t, r, `{"cate_id":1,"name":"CCTV-2","en":"cctv2"}`)

	// cate_id filter.
	w := doReq(t, r, http.MethodGet, "/admin/lives?cate_id=1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("cate_id=1 = %d, want 200", w.Code)
	}

	// status filter.
	w = doReq(t, r, http.MethodGet, "/admin/lives?status=1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=1 = %d, want 200", w.Code)
	}

	// wd filter matches en (cctv1).
	w = doReq(t, r, http.MethodGet, "/admin/lives?wd=cctv1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("wd=cctv1 = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var list struct {
		Data struct {
			Items []json.RawMessage `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode wd list: %v", err)
	}
	if len(list.Data.Items) != 1 {
		t.Fatalf("wd=cctv1 items = %d, want 1", len(list.Data.Items))
	}

	// cate_id with a leading zero → 422 (v11 LiveListFilter::isStrictUint).
	w = doReq(t, r, http.MethodGet, "/admin/lives?cate_id=01", "")
	if code, machine := adminErr(t, w); code != http.StatusUnprocessableEntity || machine != "validation_failed" {
		t.Fatalf("cate_id=01 = (%d, %q), want (422, validation_failed)", code, machine)
	}

	// status with a leading zero → 422.
	w = doReq(t, r, http.MethodGet, "/admin/lives?status=01", "")
	if code, machine := adminErr(t, w); code != http.StatusUnprocessableEntity || machine != "validation_failed" {
		t.Fatalf("status=01 = (%d, %q), want (422, validation_failed)", code, machine)
	}

	// unknown query key → 422.
	w = doReq(t, r, http.MethodGet, "/admin/lives?foo=1", "")
	if code, machine := adminErr(t, w); code != http.StatusUnprocessableEntity || machine != "validation_failed" {
		t.Fatalf("foo=1 = (%d, %q), want (422, validation_failed)", code, machine)
	}
}

// TestA2AdminChannelBatch exercises POST /admin/lives/batch.
func TestA2AdminChannelBatch(t *testing.T) {
	f := newFixture(t)
	r := f.withAdmin(nil)
	f.seedCategory(t, 1, "央视", 1)
	f.seedCategory(t, 2, "卫视", 1)

	var ids []uint32
	for i := 0; i < 2; i++ {
		ids = append(ids, createLive(t, r, `{"cate_id":1,"name":"CH-`+strconv.Itoa(i)+`"}`))
	}

	w := doReq(t, r, http.MethodPost, "/admin/lives/batch", fmt.Sprintf(`{"ids":[%d,%d],"set":{"status":0,"cate_id":2}}`, ids[0], ids[1]))
	if w.Code != http.StatusOK {
		t.Fatalf("batch = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var b struct {
		Data struct {
			Matched int `json:"matched"`
			Updated int `json:"updated"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("decode batch: %v", err)
	}
	if b.Data.Matched != 2 || b.Data.Updated != 2 {
		t.Fatalf("batch = %+v, want matched=2 updated=2", b.Data)
	}
	for _, id := range ids {
		var st struct {
			Status uint8  `gorm:"column:status"`
			CateID uint32 `gorm:"column:cate_id"`
		}
		if err := f.db.Table("live").Select("status", "cate_id").Where("id = ?", id).Take(&st).Error; err != nil {
			t.Fatalf("read live %d: %v", id, err)
		}
		if st.Status != 0 || st.CateID != 2 {
			t.Fatalf("live %d = status %d cate_id %d, want 0/2", id, st.Status, st.CateID)
		}
	}

	// batch with a non-existent cate_id → 422.
	w = doReq(t, r, http.MethodPost, "/admin/lives/batch", fmt.Sprintf(`{"ids":[%d],"set":{"cate_id":999999}}`, ids[0]))
	if code, machine := adminErr(t, w); code != http.StatusUnprocessableEntity || machine != "validation_failed" {
		t.Fatalf("batch bad cate_id = (%d, %q), want (422, validation_failed)", code, machine)
	}

	// batch with unknown set key → 422.
	w = doReq(t, r, http.MethodPost, "/admin/lives/batch", fmt.Sprintf(`{"ids":[%d],"set":{"name":"x"}}`, ids[0]))
	if code, machine := adminErr(t, w); code != http.StatusUnprocessableEntity || machine != "validation_failed" {
		t.Fatalf("batch unknown set key = (%d, %q), want (422, validation_failed)", code, machine)
	}
}

// TestA3PublicListAndCategories exercises GET /api/lives and
// GET /api/live-categories.
func TestA3PublicListAndCategories(t *testing.T) {
	f := newFixture(t)
	f.seedCategory(t, 1, "央视", 1)
	f.seedCategory(t, 2, "停用台", 0)
	admin := f.withAdmin(nil)
	createLive(t, admin, `{"cate_id":1,"name":"CCTV-1"}`)
	createLive(t, admin, `{"cate_id":0,"name":"NO-CATE"}`)

	pub := f.withPublic()

	// GET /api/lives → items.
	w := doReq(t, pub, http.MethodGet, "/api/lives", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/lives = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	data := publicData(t, w)
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(data["items"], &list.Items); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	if len(list.Items) != 2 {
		t.Fatalf("public live items = %d, want 2 (status=1 only)", len(list.Items))
	}

	// Unknown query key → 422.
	w = doReq(t, pub, http.MethodGet, "/api/lives?foo=1", "")
	if code, machine := publicErr(t, w); code != http.StatusUnprocessableEntity || machine != "validation_failed" {
		t.Fatalf("unknown key = (%d, %q), want (422, validation_failed)", code, machine)
	}

	// cate_id=0 → 422 (gt:0).
	w = doReq(t, pub, http.MethodGet, "/api/lives?cate_id=0", "")
	if code, machine := publicErr(t, w); code != http.StatusUnprocessableEntity || machine != "validation_failed" {
		t.Fatalf("cate_id=0 = (%d, %q), want (422, validation_failed)", code, machine)
	}

	// GET /api/live-categories → only status=1, items trimmed to id/name/en/pic.
	w = doReq(t, pub, http.MethodGet, "/api/live-categories", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/live-categories = %d", w.Code)
	}
	data = publicData(t, w)
	var cats struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(data["items"], &cats.Items); err != nil {
		t.Fatalf("decode category items: %v", err)
	}
	if len(cats.Items) != 1 {
		t.Fatalf("public category items = %d, want 1 (status=1 only)", len(cats.Items))
	}
	assertKeys(t, cats.Items[0], []string{"id", "name", "en", "pic"}, "PublicLiveCategory")
}

// TestA4HitCountsAnd404 asserts POST /api/lives/:id/hit returns the four
// counters (200 with a body) and a single 404 for disabled/missing channels.
func TestA4HitCountsAnd404(t *testing.T) {
	f := newFixture(t)
	f.seedCategory(t, 1, "央视", 1)
	admin := f.withAdmin(nil)
	id := createLive(t, admin, `{"cate_id":1,"name":"CCTV-1"}`)

	pub := f.withPublic()
	w := doReq(t, pub, http.MethodPost, "/api/lives/"+strconv.Itoa(int(id))+"/hit", "")
	if w.Code != http.StatusOK {
		t.Fatalf("hit = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	data := publicData(t, w)
	assertKeys(t, data, []string{"hits", "hits_day", "hits_week", "hits_month"}, "hit echo")

	// Disabled → 404.
	id2 := createLive(t, admin, `{"cate_id":1,"name":"DISABLED"}`)
	if err := f.db.Exec(`UPDATE live SET status = 0 WHERE id = ?`, id2).Error; err != nil {
		t.Fatalf("disable: %v", err)
	}
	w = doReq(t, pub, http.MethodPost, "/api/lives/"+strconv.Itoa(int(id2))+"/hit", "")
	if code, machine := publicErr(t, w); code != http.StatusNotFound || machine != "not_found" {
		t.Fatalf("disabled hit = (%d, %q), want (404, not_found)", code, machine)
	}

	// Missing → 404.
	w = doReq(t, pub, http.MethodPost, "/api/lives/999999/hit", "")
	if code, machine := publicErr(t, w); code != http.StatusNotFound || machine != "not_found" {
		t.Fatalf("missing hit = (%d, %q), want (404, not_found)", code, machine)
	}
}

// ==================================================================
// Contract: the admin write/detail responses carry the full OpenAPI key sets
// (the wave8 R09 P1 fix: hits*/hits_at/created_at/updated_at present).
// ==================================================================

var adminLiveKeys = []string{
	"id", "cate_id", "name", "sub", "en", "pic", "status", "is_locked", "sort",
	"level", "hits", "hits_day", "hits_week", "hits_month", "blurb", "content",
	"hits_at", "created_at", "updated_at", "urls", "i18n",
}

var adminLiveListItemKeys = []string{
	"id", "cate_id", "name", "en", "status", "sort", "level", "is_locked", "pic",
	"hits", "hits_day", "hits_week", "hits_month", "updated_at",
}

// TestContractAdminLiveFullKeys asserts POST /admin/lives and GET /admin/lives/:id
// return the full 21-key OpenAPI `Live` shape (hits*/hits_at/created_at/
// updated_at/urls/i18n all present) — the previous P1 gap.
func TestContractAdminLiveFullKeys(t *testing.T) {
	f := newFixture(t)
	r := f.withAdmin(nil)
	f.seedCategory(t, 1, "央视", 1)

	w := doReq(t, r, http.MethodPost, "/admin/lives", `{"cate_id":1,"name":"CCTV-1","urls":[{"sort":1,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"}],"i18n":{"en":{"name":"CCTV-1 EN"}}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	data := adminData(t, w)
	assertKeys(t, data, adminLiveKeys, "Live")

	// hits_at must be JSON null for a never-hit channel; hits* must be 0.
	var created struct {
		ID     uint32          `json:"id"`
		HitsAt json.RawMessage `json:"hits_at"`
		Hits   uint32          `json:"hits"`
	}
	if err := json.Unmarshal(mustMarshal(t, data), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if string(created.HitsAt) != "null" {
		t.Fatalf("hits_at = %s, want null", string(created.HitsAt))
	}
	if created.Hits != 0 {
		t.Fatalf("hits = %d, want 0", created.Hits)
	}

	// GET detail returns the same 21 keys.
	w = doReq(t, r, http.MethodGet, "/admin/lives/"+strconv.Itoa(int(created.ID)), "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET detail = %d", w.Code)
	}
	assertKeys(t, adminData(t, w), adminLiveKeys, "Live detail")
}

// TestContractAdminListItemKeys asserts GET /admin/lives returns the 14-key
// OpenAPI `LiveListItem` shape (no sub/blurb/urls/content).
func TestContractAdminListItemKeys(t *testing.T) {
	f := newFixture(t)
	r := f.withAdmin(nil)
	f.seedCategory(t, 1, "央视", 1)
	createLive(t, r, `{"cate_id":1,"name":"CCTV-1"}`)

	w := doReq(t, r, http.MethodGet, "/admin/lives", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list = %d", w.Code)
	}
	var list struct {
		Data struct {
			Items []map[string]json.RawMessage `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Data.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(list.Data.Items))
	}
	assertKeys(t, list.Data.Items[0], adminLiveListItemKeys, "LiveListItem")
}

// TestContractAdminCategoryFullKeys asserts POST/PUT /admin/live-categories and
// GET /admin/live-categories/:id return the full 8-key OpenAPI `LiveCategory`
// shape (created_at/updated_at present) — the previous P1 gap.
func TestContractAdminCategoryFullKeys(t *testing.T) {
	f := newFixture(t)
	r := f.withAdmin(nil)

	w := doReq(t, r, http.MethodPost, "/admin/live-categories", `{"name":"央视"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create category = %d (body %s)", w.Code, w.Body.String())
	}
	data := adminData(t, w)
	assertKeys(t, data, []string{"id", "name", "en", "pic", "sort", "status", "created_at", "updated_at"}, "LiveCategory")

	var created struct {
		ID uint32 `json:"id"`
	}
	if err := json.Unmarshal(mustMarshal(t, data), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}

	w = doReq(t, r, http.MethodGet, "/admin/live-categories/"+strconv.Itoa(int(created.ID)), "")
	if w.Code != http.StatusOK {
		t.Fatalf("detail category = %d", w.Code)
	}
	assertKeys(t, adminData(t, w), []string{"id", "name", "en", "pic", "sort", "status", "created_at", "updated_at"}, "LiveCategory detail")
}

// mustMarshal re-marshals a decoded data map so json.Unmarshal into a struct
// with the snake_case keys works in one step.
func mustMarshal(t *testing.T, m map[string]json.RawMessage) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}
