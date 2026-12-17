package auditrules

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/auditrule"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestD02 is the D02 domain entry for the /admin/vod-audit-rules +
// /admin/audit-hits HTTP slice (docs/AGENTS.md requires a TestDxx entry; run
// with -run '^TestD02$'). It runs the six acceptance endpoints V13021-V13249
// from reference/raw/trace.tsv (lines 161-166) as named subtests, each with a
// success assertion plus the identity/permission/validation counter-example
// the trace row demands — no skip, no empty run.
func TestD02(t *testing.T) {
	t.Run("V13021_RuleList", testV13021RuleList)
	t.Run("V13076_RuleCreate", testV13076RuleCreate)
	t.Run("V13124_RuleUpdate", testV13124RuleUpdate)
	t.Run("V13166_RuleDelete", testV13166RuleDelete)
	t.Run("V13196_RuleHits", testV13196RuleHits)
	t.Run("V13249_HitList", testV13249HitList)
}

// fixture wires the real auditrule Service / HitService / Flusher over one
// temp-file SQLite database plus an in-memory buffer, and an Api with a
// wildcard (super-admin) actor. All data is synthetic.
type fixture struct {
	api  *Api
	db   *gorm.DB
	svc  *auditrule.Service
	hits *auditrule.HitService
	fl   *auditrule.Flusher
	buf  *auditrule.MemoryBuffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "auditrules.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	if err := db.AutoMigrate(&auditrule.Rule{}, &auditrule.Hit{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	svc := auditrule.New(db)
	buf := auditrule.NewMemoryBuffer()
	hits := auditrule.NewHitService(db, buf)
	fl := auditrule.NewFlusher(db)
	return &fixture{
		api:  NewApi(svc, hits, wildcardActor()),
		db:   db,
		svc:  svc,
		hits: hits,
		fl:   fl,
		buf:  buf,
	}
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAuditRulesRouter(r.Group("/admin"), api)
	return r
}

// --- synthetic actors ---

type fakeActor struct {
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return 1, f.set, f.err
}

func wildcardActor() fakeActor {
	return fakeActor{set: permissions.NewSet(permissions.Wildcard)}
}

func actorWith(actions ...permissions.Action) fakeActor {
	return fakeActor{set: permissions.NewSet(actions...)}
}

type errActor struct{}

func (errActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return 0, nil, errors.New("auditrules: resolve failed")
}

func act(path, method string) permissions.Action {
	return permissions.Action{Path: path, Method: method}
}

// --- request / envelope helpers ---

type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func doJSON(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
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

func errCode(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

func idOf(t *testing.T, env envelope) uint32 {
	t.Helper()
	v, ok := env.Data["id"].(float64)
	if !ok {
		t.Fatalf("envelope has no numeric id: %#v", env.Data)
	}
	return uint32(v)
}

func itoa(id uint32) string { return strconv.FormatUint(uint64(id), 10) }

func strptr(s string) *string { return &s }
func intptr(i int) *int       { return &i }

func countRules(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&auditrule.Rule{}).Count(&n).Error; err != nil {
		t.Fatalf("count rules: %v", err)
	}
	return n
}

func countHits(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&auditrule.Hit{}).Count(&n).Error; err != nil {
		t.Fatalf("count hits: %v", err)
	}
	return n
}

// readOnlyActor authorizes exactly the three read actions (list / hits / hit
// list), never a write.
func readOnlyActor() fakeActor {
	return actorWith(
		act("/admin/vod-audit-rules", http.MethodGet),
		act("/admin/vod-audit-rules/:id/hits", http.MethodGet),
		act("/admin/audit-hits", http.MethodGet),
	)
}

func testV13021RuleList(t *testing.T) {
	fx := newFixture(t)
	ctx := context.Background()

	mk := func(name, typ string, action, status, sort int) {
		t.Helper()
		if _, err := fx.svc.Create(ctx, auditrule.Input{
			Name: strptr(name), Type: strptr(typ), Pattern: strptr("kw"),
			Action: intptr(action), Status: intptr(status), Sort: intptr(sort),
		}); err != nil {
			t.Fatalf("Create %s: %v", name, err)
		}
	}
	mk("c规则", "pic_empty", 1, 1, 10)
	mk("a规则", "title_keyword", 2, 1, 1)
	mk("b规则", "pic_invalid", 0, 0, 5)

	r := newRouter(fx.api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/vod-audit-rules", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list = %d / %+v", w.Code, env)
	}
	if env.Data["items"] == nil || env.Data["pagination"] == nil {
		t.Fatalf("list missing items/pagination: %#v", env.Data)
	}
	items, _ := env.Data["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}
	first, _ := items[0].(map[string]any)
	if first["name"] != "a规则" {
		t.Fatalf("items[0].name = %#v, want a规则 (sort asc, id desc)", first["name"])
	}

	// status=0 filter → only b规则; type=pic_empty → only c规则.
	w, env = doJSON(t, r, http.MethodGet, "/admin/vod-audit-rules?status=0", "")
	items, _ = env.Data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["name"] != "b规则" {
		t.Fatalf("status=0 items = %d / %#v, want only b规则", len(items), items)
	}
	w, env = doJSON(t, r, http.MethodGet, "/admin/vod-audit-rules?type=pic_empty", "")
	items, _ = env.Data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["name"] != "c规则" {
		t.Fatalf("type=pic_empty items = %d / %#v, want only c规则", len(items), items)
	}

	// query-boundary counter-examples → 422.
	for _, q := range []string{"foo=1", "page=0", "per_page=101", "status=2", "status=02", "type=foo"} {
		w, env := doJSON(t, r, http.MethodGet, "/admin/vod-audit-rules?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", q, w.Code, errCode(env))
		}
	}
	longWD := strings.Repeat("字", 101)
	if w, env := doJSON(t, r, http.MethodGet, "/admin/vod-audit-rules?wd="+longWD, ""); w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
		t.Fatalf("wd>100 = %d/%q, want 422 validation_failed", w.Code, errCode(env))
	}

	// identity counter-example: failing actor → 401; nil actor (default deny)
	// → 403.
	if w, _ := doJSON(t, newRouter(NewApi(fx.svc, fx.hits, errActor{})), http.MethodGet, "/admin/vod-audit-rules", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("list with failing actor = %d, want 401", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewApi(fx.svc, fx.hits, nil)), http.MethodGet, "/admin/vod-audit-rules", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list with nil actor = %d, want 403", w.Code)
	}
}

func testV13076RuleCreate(t *testing.T) {
	fx := newFixture(t)
	r := newRouter(fx.api)

	// valid create with defaults (type=pic_empty → action=2, status=1, sort=0).
	w, env := doJSON(t, r, http.MethodPost, "/admin/vod-audit-rules", `{"name":"测试规则","type":"pic_empty"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create = %d / %+v", w.Code, env)
	}
	if env.Data["type"] != "pic_empty" || env.Data["action"] != float64(2) || env.Data["status"] != float64(1) || env.Data["sort"] != float64(0) {
		t.Fatalf("create defaults = %#v, want pic_empty/2/1/0", env.Data)
	}

	// acceptance: type ∉ {title_keyword,pic_empty,pic_invalid} → 422;
	// action ∉ {0,1,2} → 422; plus the other v11 validation rejections — none
	// writes a row.
	before := countRules(t, fx.db)
	for _, body := range []string{
		`{"name":"x","type":"foo"}`,
		`{"name":"x","action":3}`,
		`{"name":"x","action":-1}`,
		`{"name":"   "}`,
		`{"name":"x","type":"title_keyword","pattern":"  "}`,
		`{"name":"x","status":2}`,
		`{"name":"x","extra":1}`,    // unknown key
		`{"name":null}`,             // null value
		`{"name":123}`,              // wrong type
		`{"name":"x","action":"2"}`, // string action (strict)
		`{"name":"x","sort":1.5}`,   // non-integer number
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/vod-audit-rules", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}
	if got := countRules(t, fx.db); got != before {
		t.Fatalf("invalid creates wrote rows: %d -> %d", before, got)
	}

	// explicit valid create (negative sort, title_keyword with pattern).
	w, env = doJSON(t, r, http.MethodPost, "/admin/vod-audit-rules", `{"name":"驳回","type":"title_keyword","pattern":"敏感词","action":2,"remark":"命中","status":1,"sort":-5}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("explicit create = %d / %+v", w.Code, env)
	}
	if env.Data["sort"] != float64(-5) || env.Data["pattern"] != "敏感词" {
		t.Fatalf("explicit create fields = %#v", env.Data)
	}

	// permission counter-example: read-only actor must not create → 403.
	roAPI := NewApi(fx.svc, fx.hits, readOnlyActor())
	if w, _ := doJSON(t, newRouter(roAPI), http.MethodPost, "/admin/vod-audit-rules", `{"name":"y"}`); w.Code != http.StatusForbidden {
		t.Fatalf("create without create point = %d, want 403", w.Code)
	}
}

func testV13124RuleUpdate(t *testing.T) {
	fx := newFixture(t)
	r := newRouter(fx.api)

	_, env := doJSON(t, r, http.MethodPost, "/admin/vod-audit-rules", `{"name":"原名","type":"pic_empty","action":1,"remark":"旧备注","status":1,"sort":3}`)
	id := idOf(t, env)

	// partial update keeps unsubmitted fields.
	w, env := doJSON(t, r, http.MethodPut, "/admin/vod-audit-rules/"+itoa(id), `{"name":"新名"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("update = %d / %+v", w.Code, env)
	}
	if env.Data["name"] != "新名" || env.Data["type"] != "pic_empty" || env.Data["action"] != float64(1) || env.Data["remark"] != "旧备注" || env.Data["sort"] != float64(3) {
		t.Fatalf("partial update merged = %#v", env.Data)
	}

	// invalid type / action → 422, stored value unchanged.
	for _, body := range []string{`{"type":"nope"}`, `{"action":9}`} {
		w, env := doJSON(t, r, http.MethodPut, "/admin/vod-audit-rules/"+itoa(id), body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}

	// missing id → 404; non-digit id → 404 (v11 \d+ route pattern).
	if w, _ := doJSON(t, r, http.MethodPut, "/admin/vod-audit-rules/999999", `{"name":"x"}`); w.Code != http.StatusNotFound {
		t.Fatalf("update missing = %d, want 404", w.Code)
	}
	if w, _ := doJSON(t, r, http.MethodPut, "/admin/vod-audit-rules/abc", `{"name":"x"}`); w.Code != http.StatusNotFound {
		t.Fatalf("update non-digit = %d, want 404", w.Code)
	}

	// the stored name is still "新名" (invalid updates did not mutate).
	var row auditrule.Rule
	if err := fx.db.First(&row, id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.Name != "新名" || row.Type != "pic_empty" || row.Action != 1 {
		t.Fatalf("row after invalid updates = %+v, want name=新名 type=pic_empty action=1", row)
	}
}

func testV13166RuleDelete(t *testing.T) {
	fx := newFixture(t)
	r := newRouter(fx.api)

	_, env := doJSON(t, r, http.MethodPost, "/admin/vod-audit-rules", `{"name":"待删","type":"pic_empty"}`)
	id := idOf(t, env)

	if w, _ := doJSON(t, r, http.MethodDelete, "/admin/vod-audit-rules/"+itoa(id), ""); w.Code != http.StatusOK {
		t.Fatalf("delete = %d, want 200", w.Code)
	}
	if got := countRules(t, fx.db); got != 0 {
		t.Fatalf("after delete count = %d, want 0", got)
	}

	// delete missing → 404; non-digit → 404.
	if w, _ := doJSON(t, r, http.MethodDelete, "/admin/vod-audit-rules/999999", ""); w.Code != http.StatusNotFound {
		t.Fatalf("delete missing = %d, want 404", w.Code)
	}
	if w, _ := doJSON(t, r, http.MethodDelete, "/admin/vod-audit-rules/abc", ""); w.Code != http.StatusNotFound {
		t.Fatalf("delete non-digit = %d, want 404", w.Code)
	}

	// permission counter-example: read-only actor → 403.
	roAPI := NewApi(fx.svc, fx.hits, readOnlyActor())
	if w, _ := doJSON(t, newRouter(roAPI), http.MethodDelete, "/admin/vod-audit-rules/"+itoa(id), ""); w.Code != http.StatusForbidden {
		t.Fatalf("delete without delete point = %d, want 403", w.Code)
	}
}

func testV13196RuleHits(t *testing.T) {
	fx := newFixture(t)
	ctx := context.Background()
	r := newRouter(fx.api)

	_, env := doJSON(t, r, http.MethodPost, "/admin/vod-audit-rules", `{"name":"规则A","type":"title_keyword","pattern":"a","action":2}`)
	id := idOf(t, env)

	// Acceptance: hits are recorded through the async buffer (Record) and only
	// reach vod_audit_rule_hit after the flusher drains the buffer — the save
	// path is never blocked by a hit write.
	for i := 0; i < 3; i++ {
		if err := fx.hits.Record(ctx, auditrule.HitInput{RuleID: id, RuleName: "规则A", Action: 2, VodID: uint32(i), VodName: "片", Remark: "r"}); err != nil {
			t.Fatal(err)
		}
	}
	if got := countHits(t, fx.db); got != 0 {
		t.Fatalf("after Record, hits table = %d rows, want 0 (still buffered)", got)
	}
	res, err := fx.fl.Flush(ctx, fx.buf)
	if err != nil {
		t.Fatalf("Flush err = %v", err)
	}
	if res.Rows != 3 {
		t.Fatalf("Flush rows = %d, want 3", res.Rows)
	}

	// GET hits → {rule_id, hits, samples}.
	w, env := doJSON(t, r, http.MethodGet, "/admin/vod-audit-rules/"+itoa(id)+"/hits", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("hits = %d / %+v", w.Code, env)
	}
	if env.Data["rule_id"] != float64(id) || env.Data["hits"] != float64(3) {
		t.Fatalf("hits rule_id/hits = %#v/%#v, want %d/3", env.Data["rule_id"], env.Data["hits"], id)
	}
	samples, _ := env.Data["samples"].([]any)
	if len(samples) != 3 {
		t.Fatalf("samples = %d, want 3", len(samples))
	}
	s0, _ := samples[0].(map[string]any)
	if s0["vod_id"] != float64(2) {
		t.Fatalf("samples[0].vod_id = %#v, want 2 (id desc)", s0["vod_id"])
	}

	// limit caps samples (count unchanged).
	w, env = doJSON(t, r, http.MethodGet, "/admin/vod-audit-rules/"+itoa(id)+"/hits?limit=1", "")
	if w.Code != http.StatusOK || env.Data["hits"] != float64(3) {
		t.Fatalf("hits limit = %d / %#v", w.Code, env.Data)
	}
	if samples, _ := env.Data["samples"].([]any); len(samples) != 1 {
		t.Fatalf("samples with limit=1 = %d, want 1", len(samples))
	}

	// counter-examples: unknown key / out-of-range limit → 422; missing rule → 404.
	for _, q := range []string{"foo=1", "limit=0", "limit=101"} {
		w, env := doJSON(t, r, http.MethodGet, "/admin/vod-audit-rules/"+itoa(id)+"/hits?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("hits %s = %d/%q, want 422 validation_failed", q, w.Code, errCode(env))
		}
	}
	if w, _ := doJSON(t, r, http.MethodGet, "/admin/vod-audit-rules/999999/hits", ""); w.Code != http.StatusNotFound {
		t.Fatalf("hits missing rule = %d, want 404", w.Code)
	}
}

func testV13249HitList(t *testing.T) {
	fx := newFixture(t)
	ctx := context.Background()
	r := newRouter(fx.api)

	_, env1 := doJSON(t, r, http.MethodPost, "/admin/vod-audit-rules", `{"name":"规则A","type":"title_keyword","pattern":"a","action":2}`)
	id1 := idOf(t, env1)
	_, env2 := doJSON(t, r, http.MethodPost, "/admin/vod-audit-rules", `{"name":"规则B","type":"pic_empty","action":1}`)
	id2 := idOf(t, env2)

	// Seed hits across the two rules via the async buffer, then flush.
	for i := 0; i < 3; i++ {
		if err := fx.hits.Record(ctx, auditrule.HitInput{RuleID: id1, RuleName: "规则A", Action: 2, VodID: uint32(i), VodName: "片", Remark: "r"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := fx.hits.Record(ctx, auditrule.HitInput{RuleID: id2, RuleName: "规则B", Action: 1, VodID: 7, VodName: "片", Remark: "r"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.fl.Flush(ctx, fx.buf); err != nil {
		t.Fatalf("Flush err = %v", err)
	}

	// Acceptance: cross-rule paginated list.
	w, env := doJSON(t, r, http.MethodGet, "/admin/audit-hits", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list = %d / %+v", w.Code, env)
	}
	items, _ := env.Data["items"].([]any)
	if len(items) != 4 {
		t.Fatalf("items = %d, want 4", len(items))
	}
	pagination, _ := env.Data["pagination"].(map[string]any)
	if pagination["total"] != float64(4) {
		t.Fatalf("pagination.total = %#v, want 4", pagination["total"])
	}

	// rule_id filter → only rule B's single hit.
	w, env = doJSON(t, r, http.MethodGet, "/admin/audit-hits?rule_id="+itoa(id2), "")
	items, _ = env.Data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("rule_id filter items = %d, want 1", len(items))
	}
	it, _ := items[0].(map[string]any)
	if it["rule_id"] != float64(id2) || it["action"] != float64(1) {
		t.Fatalf("filtered item = %#v, want rule_id=%d action=1", it, id2)
	}

	// cross-rule pagination: per_page=2 → 2 items, total 4, total_pages 2.
	w, env = doJSON(t, r, http.MethodGet, "/admin/audit-hits?per_page=2", "")
	items, _ = env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("per_page=2 items = %d, want 2", len(items))
	}
	pagination, _ = env.Data["pagination"].(map[string]any)
	if pagination["total"] != float64(4) || pagination["total_pages"] != float64(2) {
		t.Fatalf("pagination = %#v, want total=4 total_pages=2", pagination)
	}

	// counter-examples: unknown key / bad rule_id → 422.
	for _, q := range []string{"foo=1", "rule_id=0", "rule_id=abc"} {
		w, env := doJSON(t, r, http.MethodGet, "/admin/audit-hits?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("audit-hits %s = %d/%q, want 422 validation_failed", q, w.Code, errCode(env))
		}
	}

	// permission counter-example: actor without read → 403.
	noRead := actorWith(act("/admin/vod-audit-rules", http.MethodPost))
	noReadAPI := NewApi(fx.svc, fx.hits, noRead)
	if w, _ := doJSON(t, newRouter(noReadAPI), http.MethodGet, "/admin/audit-hits", ""); w.Code != http.StatusForbidden {
		t.Fatalf("audit-hits without read = %d, want 403", w.Code)
	}
}
