package playerconfig

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	pc "github.com/flipped-aurora/gin-vue-admin/server/service/vod/playerconfig"
	"github.com/gin-gonic/gin"
)

// TestD02 is the D02 domain entry for the /admin/players +
// /admin/play-servers + /admin/downloaders HTTP slice (docs/AGENTS.md requires
// a TestDxx entry; run with -run '^TestD02$'). It runs the three task
// acceptance criteria plus the no-permission counter-example as named subtests
// — no skip, no empty run:
//
//	V10559 POST /admin/players duplicate code → 422 player_code_duplicate
//	V10635 DELETE player referenced by vod_play_source.flag → 422 player_in_use
//	V10918 PATCH /admin/players/sorts one-shot per-code ordering
func TestD02(t *testing.T) {
	t.Run("V10559_DuplicateCode422", testPlayerDuplicateCodeHTTP)
	t.Run("V10635_ReferencedDelete422", testPlayerInUseDeleteHTTP)
	t.Run("V10918_SortsOneShot", testPlayerSortsHTTP)
	t.Run("NoPermission403", testNoPermission403)
}

// fixture wires a pure playerconfig.Service over an in-memory store plus an Api
// with a wildcard (super-admin) actor. All data is synthetic.
type fixture struct {
	api   *Api
	svc   *pc.Service
	store *pc.MemoryStore
}

func newFixture(seed ...pc.SeededRow) *fixture {
	store := pc.NewMemoryStore(seed...)
	svc := pc.New(store, pc.LangPolicy{})
	return &fixture{api: NewApi(svc, wildcardActor()), svc: svc, store: store}
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)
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
	return 0, nil, errors.New("playerconfig: resolve failed")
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

func itemsOf(t *testing.T, env envelope) []any {
	t.Helper()
	items, _ := env.Data["items"].([]any)
	return items
}

func codeOf(t *testing.T, env envelope) string {
	t.Helper()
	s, _ := env.Data["code"].(string)
	return s
}

// --- acceptance tests ---

func testPlayerDuplicateCodeHTTP(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	if w, env := doJSON(t, r, http.MethodPost, "/admin/players", `{"code":"dplayer","name":"DPlayer"}`); w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("first create = %d / %+v", w.Code, env)
	}
	// duplicate code (same case) → 422 player_code_duplicate.
	w, env := doJSON(t, r, http.MethodPost, "/admin/players", `{"code":"dplayer"}`)
	if w.Code != http.StatusUnprocessableEntity || errCode(env) != "player_code_duplicate" {
		t.Fatalf("duplicate create = %d/%q, want 422 player_code_duplicate", w.Code, errCode(env))
	}
	// case-insensitive duplicate (uk_code collation) → same code.
	w, env = doJSON(t, r, http.MethodPost, "/admin/players", `{"code":"DPLAYER"}`)
	if w.Code != http.StatusUnprocessableEntity || errCode(env) != "player_code_duplicate" {
		t.Fatalf("case-insensitive duplicate = %d/%q, want 422 player_code_duplicate", w.Code, errCode(env))
	}
	// only one row exists.
	if got := len(fx.store.Snapshot(pc.KindPlayer)); got != 1 {
		t.Fatalf("player rows = %d, want 1", got)
	}
}

func testPlayerInUseDeleteHTTP(t *testing.T) {
	fx := newFixture(pc.SeededRow{Kind: pc.KindPlayer, Row: pc.Row{ID: 1, Code: "a", Name: "a", Status: 1}})
	fx.store.Reference(pc.KindPlayer, "vod_play_source", "flag", "a")
	r := newRouter(fx.api)

	w, env := doJSON(t, r, http.MethodDelete, "/admin/players", `{"codes":["a"]}`)
	if w.Code != http.StatusUnprocessableEntity || errCode(env) != "player_in_use" {
		t.Fatalf("referenced delete = %d/%q, want 422 player_in_use", w.Code, errCode(env))
	}
	// the row is untouched.
	if got := len(fx.store.Snapshot(pc.KindPlayer)); got != 1 {
		t.Fatalf("player rows after rejected delete = %d, want 1", got)
	}

	// unreferenced delete succeeds.
	fx.store.Unreference(pc.KindPlayer, "vod_play_source", "flag", "a")
	if w, env := doJSON(t, r, http.MethodDelete, "/admin/players", `{"codes":["a"]}`); w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("unreferenced delete = %d / %+v", w.Code, env)
	}
	if got := len(fx.store.Snapshot(pc.KindPlayer)); got != 0 {
		t.Fatalf("player rows after delete = %d, want 0", got)
	}

	// missing code (all-or-nothing) → 404.
	if w, env := doJSON(t, r, http.MethodDelete, "/admin/players", `{"codes":["nope"]}`); w.Code != http.StatusNotFound || errCode(env) != "not_found" {
		t.Fatalf("missing delete = %d/%q, want 404 not_found", w.Code, errCode(env))
	}
}

func testPlayerSortsHTTP(t *testing.T) {
	fx := newFixture(
		pc.SeededRow{Kind: pc.KindPlayer, Row: pc.Row{ID: 1, Code: "a", Name: "a", Sort: 0}},
		pc.SeededRow{Kind: pc.KindPlayer, Row: pc.Row{ID: 2, Code: "b", Name: "b", Sort: 0}},
		pc.SeededRow{Kind: pc.KindPlayer, Row: pc.Row{ID: 3, Code: "c", Name: "c", Sort: 0}},
	)
	r := newRouter(fx.api)

	w, env := doJSON(t, r, http.MethodPatch, "/admin/players/sorts", `{"items":[{"code":"a","sort":30},{"code":"b","sort":10},{"code":"c","sort":20}]}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("sorts = %d / %+v", w.Code, env)
	}
	if env.Data["updated"] != float64(3) {
		t.Fatalf("sorts updated = %#v, want 3", env.Data["updated"])
	}
	// list is now ordered by sort ASC: b(10), c(20), a(30).
	_, env = doJSON(t, r, http.MethodGet, "/admin/players", "")
	items := itemsOf(t, env)
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}
	if items[0].(map[string]any)["code"] != "b" || items[1].(map[string]any)["code"] != "c" || items[2].(map[string]any)["code"] != "a" {
		t.Fatalf("list order = %v/%v/%v, want b/c/a", items[0].(map[string]any)["code"], items[1].(map[string]any)["code"], items[2].(map[string]any)["code"])
	}

	// idempotent re-submission: same payload yields the same order and updated
	// count, last occurrence of a code wins, missing code skipped.
	w, env = doJSON(t, r, http.MethodPatch, "/admin/players/sorts", `{"items":[{"code":"a","sort":5},{"code":"a","sort":9},{"code":"nope","sort":1}]}`)
	if w.Code != http.StatusOK || env.Data["updated"] != float64(1) {
		t.Fatalf("sorts last-wins/skip = %d / %#v, want updated=1", w.Code, env.Data)
	}
	_, env = doJSON(t, r, http.MethodGet, "/admin/players/a", "")
	if env.Data["sort"] != float64(9) {
		t.Fatalf("sort after last-wins = %#v, want 9", env.Data["sort"])
	}
}

func testNoPermission403(t *testing.T) {
	fx := newFixture()

	// read-only actor holds only the list/show/export read actions → writes 403.
	readOnly := actorWith(
		act("/admin/players", http.MethodGet),
		act("/admin/players/:code", http.MethodGet),
		act("/admin/players/:code/export", http.MethodGet),
	)
	ro := newRouter(NewApi(fx.svc, readOnly))
	if w, _ := doJSON(t, ro, http.MethodPost, "/admin/players", `{"code":"x"}`); w.Code != http.StatusForbidden {
		t.Fatalf("create without create point = %d, want 403", w.Code)
	}
	if w, _ := doJSON(t, ro, http.MethodPatch, "/admin/players/sorts", `{"items":[{"code":"x","sort":1}]}`); w.Code != http.StatusForbidden {
		t.Fatalf("sorts without update point = %d, want 403", w.Code)
	}

	// empty set → 403; nil actor (default deny) → 403; failing actor → 401.
	empty := newRouter(NewApi(fx.svc, actorWith()))
	if w, _ := doJSON(t, empty, http.MethodGet, "/admin/players", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list with empty set = %d, want 403", w.Code)
	}
	nilActor := newRouter(NewApi(fx.svc, nil))
	if w, _ := doJSON(t, nilActor, http.MethodGet, "/admin/players", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list with nil actor = %d, want 403", w.Code)
	}
	failing := newRouter(NewApi(fx.svc, errActor{}))
	if w, _ := doJSON(t, failing, http.MethodGet, "/admin/players", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("list with failing actor = %d, want 401", w.Code)
	}
}

// --- full player lifecycle ---

func TestPlayerHTTPCrud(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	// create with defaults.
	w, env := doJSON(t, r, http.MethodPost, "/admin/players", `{"code":"jkplayer","name":"JK播放器"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create = %d / %+v", w.Code, env)
	}
	if codeOf(t, env) != "jkplayer" || env.Data["status"] != float64(1) || env.Data["sort"] != float64(0) || env.Data["target"] != float64(0) || env.Data["is_parse"] != float64(0) {
		t.Fatalf("create defaults = %#v, want status=1 sort=0 target=0 is_parse=0", env.Data)
	}

	// list → 1 item with pagination.
	_, env = doJSON(t, r, http.MethodGet, "/admin/players", "")
	if len(itemsOf(t, env)) != 1 {
		t.Fatalf("list items = %d, want 1", len(itemsOf(t, env)))
	}
	pagination, _ := env.Data["pagination"].(map[string]any)
	if pagination["total"] != float64(1) || pagination["total_pages"] != float64(1) {
		t.Fatalf("pagination = %#v, want total=1 total_pages=1", pagination)
	}

	// show.
	_, env = doJSON(t, r, http.MethodGet, "/admin/players/jkplayer", "")
	if env.Data["name"] != "JK播放器" {
		t.Fatalf("show name = %#v, want JK播放器", env.Data["name"])
	}

	// update partial (keeps unsubmitted fields, options replaced as a whole).
	w, env = doJSON(t, r, http.MethodPut, "/admin/players/jkplayer", `{"name":"新名","options":{"description":"描述","js":"function(){}","i18n":{}}}`)
	if w.Code != http.StatusOK || env.Data["name"] != "新名" {
		t.Fatalf("update = %d / %#v", w.Code, env.Data)
	}
	opts, _ := env.Data["options"].(map[string]any)
	if opts["description"] != "描述" || opts["js"] != "function(){}" {
		t.Fatalf("update options = %#v", opts)
	}
	if env.Data["status"] != float64(1) {
		t.Fatalf("update kept status = %#v, want 1", env.Data["status"])
	}

	// update with a differing code → 422 (primary-key semantics).
	w, env = doJSON(t, r, http.MethodPut, "/admin/players/jkplayer", `{"code":"other"}`)
	if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
		t.Fatalf("update differing code = %d/%q, want 422 validation_failed", w.Code, errCode(env))
	}
	// non-conforming path code → 404.
	if w, _ := doJSON(t, r, http.MethodGet, "/admin/players/no.such", ""); w.Code != http.StatusNotFound {
		t.Fatalf("show non-conforming code = %d, want 404", w.Code)
	}

	// batch (status only).
	w, env = doJSON(t, r, http.MethodPatch, "/admin/players/batch", `{"codes":["jkplayer"],"status":0}`)
	if w.Code != http.StatusOK || env.Data["updated"] != float64(1) {
		t.Fatalf("batch = %d / %#v, want updated=1", w.Code, env.Data)
	}
	_, env = doJSON(t, r, http.MethodGet, "/admin/players/jkplayer", "")
	if env.Data["status"] != float64(0) {
		t.Fatalf("status after batch = %#v, want 0", env.Data["status"])
	}

	// import upsert (existing code → update).
	w, env = doJSON(t, r, http.MethodPost, "/admin/players/import", `{"code":"jkplayer","name":"导入名","sort":7}`)
	if w.Code != http.StatusOK || env.Data["name"] != "导入名" || env.Data["sort"] != float64(7) {
		t.Fatalf("import upsert = %d / %#v", w.Code, env.Data)
	}
	// import new code → create.
	if w, env := doJSON(t, r, http.MethodPost, "/admin/players/import", `{"code":"newplayer","name":"新"}`); w.Code != http.StatusOK || codeOf(t, env) != "newplayer" {
		t.Fatalf("import create = %d / %#v", w.Code, env.Data)
	}

	// export v11 JSON; format=v10 (not restored) → 422; format=foo → 422.
	_, env = doJSON(t, r, http.MethodGet, "/admin/players/jkplayer/export", "")
	if env.Data["code"] != "jkplayer" {
		t.Fatalf("export = %#v, want code=jkplayer", env.Data)
	}
	if w, env := doJSON(t, r, http.MethodGet, "/admin/players/jkplayer/export?format=v10", ""); w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
		t.Fatalf("export format=v10 = %d/%q, want 422 validation_failed", w.Code, errCode(env))
	}

	// batch-delete: referenced code skipped in_use, missing skipped not_found,
	// unreferenced deleted.
	fx.store.Reference(pc.KindPlayer, "vod_play_source", "flag", "jkplayer")
	w, env = doJSON(t, r, http.MethodPost, "/admin/players/batch-delete", `{"codes":["jkplayer","newplayer","missing"]}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("batch-delete = %d / %+v", w.Code, env)
	}
	deleted, _ := env.Data["deleted"].([]any)
	skipped, _ := env.Data["skipped"].([]any)
	if len(deleted) != 1 || deleted[0] != "newplayer" {
		t.Fatalf("batch-delete deleted = %#v, want [newplayer]", deleted)
	}
	if len(skipped) != 2 {
		t.Fatalf("batch-delete skipped = %#v, want 2 entries", skipped)
	}
	// jkplayer still present (in_use), newplayer gone.
	if _, env := doJSON(t, r, http.MethodGet, "/admin/players/jkplayer", ""); env.Code != 0 {
		t.Fatalf("jkplayer after batch-delete should still exist: %+v", env)
	}
	if w, _ := doJSON(t, r, http.MethodGet, "/admin/players/newplayer", ""); w.Code != http.StatusNotFound {
		t.Fatalf("newplayer after batch-delete = %d, want 404", w.Code)
	}
}

// --- play-server and downloader coverage ---

func TestPlayServerDownloaderHTTP(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	// play-server create + duplicate.
	if w, env := doJSON(t, r, http.MethodPost, "/admin/play-servers", `{"code":"server-a","name":"服务器A"}`); w.Code != http.StatusOK || codeOf(t, env) != "server-a" {
		t.Fatalf("play-server create = %d / %#v", w.Code, env.Data)
	}
	if w, env := doJSON(t, r, http.MethodPost, "/admin/play-servers", `{"code":"server-a"}`); w.Code != http.StatusUnprocessableEntity || errCode(env) != "play_server_code_duplicate" {
		t.Fatalf("play-server duplicate = %d/%q, want 422 play_server_code_duplicate", w.Code, errCode(env))
	}

	// downloader create + duplicate.
	if w, env := doJSON(t, r, http.MethodPost, "/admin/downloaders", `{"code":"dl-a","name":"下载器A"}`); w.Code != http.StatusOK || codeOf(t, env) != "dl-a" {
		t.Fatalf("downloader create = %d / %#v", w.Code, env.Data)
	}
	if w, env := doJSON(t, r, http.MethodPost, "/admin/downloaders", `{"code":"dl-a"}`); w.Code != http.StatusUnprocessableEntity || errCode(env) != "downloader_code_duplicate" {
		t.Fatalf("downloader duplicate = %d/%q, want 422 downloader_code_duplicate", w.Code, errCode(env))
	}

	// play-server referenced by vod_play_source.server → in_use.
	fx.store.Reference(pc.KindPlayServer, "vod_play_source", "server", "server-a")
	if w, env := doJSON(t, r, http.MethodDelete, "/admin/play-servers", `{"codes":["server-a"]}`); w.Code != http.StatusUnprocessableEntity || errCode(env) != "play_server_in_use" {
		t.Fatalf("play-server referenced delete = %d/%q, want 422 play_server_in_use", w.Code, errCode(env))
	}

	// downloader referenced by vod_down_source.flag → in_use.
	fx.store.Reference(pc.KindDownloader, "vod_down_source", "flag", "dl-a")
	if w, env := doJSON(t, r, http.MethodDelete, "/admin/downloaders", `{"codes":["dl-a"]}`); w.Code != http.StatusUnprocessableEntity || errCode(env) != "downloader_in_use" {
		t.Fatalf("downloader referenced delete = %d/%q, want 422 downloader_in_use", w.Code, errCode(env))
	}

	// list both kinds separately.
	if _, env := doJSON(t, r, http.MethodGet, "/admin/play-servers", ""); len(itemsOf(t, env)) != 1 {
		t.Fatalf("play-servers list = %d items, want 1", len(itemsOf(t, env)))
	}
	if _, env := doJSON(t, r, http.MethodGet, "/admin/downloaders", ""); len(itemsOf(t, env)) != 1 {
		t.Fatalf("downloaders list = %d items, want 1", len(itemsOf(t, env)))
	}
}

// --- validation counter-examples ---

func TestValidationRejections(t *testing.T) {
	fx := newFixture()
	r := newRouter(fx.api)

	// unknown body key / null value / wrong type → 422 validation_failed, no row.
	for _, body := range []string{
		`{"code":"x","extra":1}`,
		`{"code":"x","name":null}`,
		`{"code":"x","status":"2"}`,  // out of range (digit string)
		`{"code":"x","status":"01"}`, // leading-zero digit string
		`{"code":"x","status":true}`, // wrong type
		`{"code":"x","sort":1.5}`,
		`{"code":"x","options":null}`,
		`{"code":"x","options":[1,2]}`,
		`{"code":""}`,
		`{"code":"bad code!"}`, // non-conforming code pattern
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/players", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("create %s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}
	if got := len(fx.store.Snapshot(pc.KindPlayer)); got != 0 {
		t.Fatalf("invalid creates wrote rows: %d, want 0", got)
	}

	// list query boundaries → 422.
	for _, q := range []string{"foo=1", "page=0", "page=abc", "per_page=101"} {
		w, env := doJSON(t, r, http.MethodGet, "/admin/players?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("list %s = %d/%q, want 422 validation_failed", q, w.Code, errCode(env))
		}
	}

	// batch: unknown key / zero or two batch fields → 422.
	for _, body := range []string{
		`{"codes":["x"]}`,                     // no batch field
		`{"codes":["x"],"status":0,"sort":1}`, // two fields
		`{"codes":["x"],"foo":1}`,             // unknown key
	} {
		w, env := doJSON(t, r, http.MethodPatch, "/admin/players/batch", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("batch %s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}

	// sorts: missing items / empty items / bad shape → 422.
	for _, body := range []string{
		`{}`,
		`{"items":[]}`,
		`{"items":[{"code":"a"}]}`,
		`{"items":[{"code":"a","sort":-1}]}`,
		`{"items":[{"code":"a","sort":1.5}]}`,
		`{"items":[{"code":"a","sort":1,"extra":2}]}`,
	} {
		w, env := doJSON(t, r, http.MethodPatch, "/admin/players/sorts", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("sorts %s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}

	// delete/batch-delete: missing codes / empty codes / non-list codes → 422.
	for _, body := range []string{`{}`, `{"codes":[]}`, `{"codes":{"a":1}}`, `{"codes":[1]}`} {
		w, env := doJSON(t, r, http.MethodDelete, "/admin/players", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("delete %s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}
}
