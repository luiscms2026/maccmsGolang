package themedesign

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	themedesignsvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/themedesign"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

const testDir = "mydir"

// fixedBase is the deterministic clock origin. The seqClock advances one
// millisecond per call so history timestamps (YmdHis + 3 ms digits) are
// distinct and strictly increasing.
var fixedBase = time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC)

type seqClock struct{ t time.Time }

func (c *seqClock) now() time.Time {
	t := c.t
	c.t = c.t.Add(time.Millisecond)
	return t
}

// staticActor is a synthetic ActorResolver returning a fixed permission set and
// optional error, mirroring the test stand-ins of the sibling adapters.
type staticActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, s.err
}

var errResolve = errors.New("themedesign: resolve failed")

// recordingActivate records SetActiveTemplate calls (injected via
// WithActivateStore) so the activate test can prove the service is reached.
type recordingActivate struct {
	dirs []string
	err  error
}

func (r *recordingActivate) SetActiveTemplate(_ context.Context, dir string) error {
	r.dirs = append(r.dirs, dir)
	return r.err
}

// recordingInvalidator counts InvalidateDefaultSite calls.
type recordingInvalidator struct{ calls int }

func (r *recordingInvalidator) InvalidateDefaultSite(context.Context) error { r.calls++; return nil }

// permission sets -----------------------------------------------------------

func wildcardSet() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

func readSet() *permissions.Set {
	return permissions.NewSet(themeDesignReadDraft, themeDesignReadHistory)
}

func writeSet() *permissions.Set {
	return permissions.NewSet(themeDesignWriteDraft, themeDesignWriteRollback)
}

func publishSet() *permissions.Set {
	return permissions.NewSet(themeDesignPublish, themeDesignPublishActivate)
}

// wiring helpers ------------------------------------------------------------

// newService builds a themedesign.Service over an in-memory object store with a
// deterministic clock and the storage version writer. opts are forwarded to the
// service (e.g. WithActivateStore for the activate endpoint).
func newService(t *testing.T, opts ...themedesignsvc.Option) (*themedesignsvc.Service, *storage.MemoryObjectStore) {
	t.Helper()
	store := storage.NewMemoryObjectStore()
	ps := storage.New(store)
	clock := &seqClock{t: fixedBase}
	all := append([]themedesignsvc.Option{themedesignsvc.WithClock(clock.now)}, opts...)
	svc := themedesignsvc.New(store, themedesignsvc.PublisherFunc(ps.RebuildPageBuilderTheme), all...)
	return svc, store
}

// newRouter builds a test engine with the endpoint family mounted on the
// /admin group, exactly the prefix the integrator owns.
func newRouter(api *ThemeDesignApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitThemeDesignRouter(r.Group("/admin"), api)
	return r
}

// seedDir makes a theme dir "exist" by writing a current.json pointer (the
// object-storage existence criterion used by ObjectStoreDirLister).
func seedDir(t *testing.T, store *storage.MemoryObjectStore, dir string) {
	t.Helper()
	if err := store.Put(context.Background(), storage.CurrentKey(dir), []byte(`{"version":"seed","published_at":0}`)); err != nil {
		t.Fatal(err)
	}
}

// do drives the real handler through a gin engine. body is an optional JSON
// request body; it is always sent with a JSON content type.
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

const responseERROR = 7

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

// decodeErr decodes an error envelope and returns the v11 machine code.
func decodeErr(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error body %q: %v", w.Body.String(), err)
	}
	if env.Code != responseERROR {
		t.Fatalf("code = %d, want %d (%s)", env.Code, responseERROR, w.Body.String())
	}
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	code, _ := m["error"].(string)
	return code
}

// dataOf decodes the GVA success envelope {code:0,data:...} into a generic map.
func dataOf(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (%s)", env.Code, w.Body.String())
	}
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	return m
}

// publishResult decodes the POST publish payload {dir, version, history_ts}.
type publishResult struct {
	Dir       string `json:"dir"`
	Version   string `json:"version"`
	HistoryTS string `json:"history_ts"`
}

// decodePublish decodes a publish success response body.
func decodePublish(t *testing.T, w *httptest.ResponseRecorder) publishResult {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (%s)", env.Code, w.Body.String())
	}
	var p publishResult
	if err := json.Unmarshal(env.Data, &p); err != nil {
		t.Fatalf("decode publish data %q: %v", env.Data, err)
	}
	return p
}

// draftView is the decoded GET draft payload.
type draftView struct {
	Theme        string         `json:"theme"`
	Draft        map[string]any `json:"draft"`
	Published    map[string]any `json:"published"`
	HasPublished bool           `json:"has_published"`
	Defaults     map[string]any `json:"defaults"`
	PBTheme      bool           `json:"pb_theme"`
}

// decodeDraft decodes a GET draft success response body.
func decodeDraft(t *testing.T, w *httptest.ResponseRecorder) draftView {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (%s)", env.Code, w.Body.String())
	}
	var d draftView
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode draft data %q: %v", env.Data, err)
	}
	return d
}

// footerOf reads attributes.footer_copyright from a design-config map.
func footerOf(m map[string]any) string {
	attrs, _ := m["attributes"].(map[string]any)
	s, _ := attrs["footer_copyright"].(string)
	return s
}

// saveDraft drives PUT draft with the given step/data and asserts 200, returning
// the resulting draft map.
func saveDraft(t *testing.T, r *gin.Engine, step, footer string) map[string]any {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"step": step,
		"data": map[string]any{"footer_copyright": footer},
	})
	if err != nil {
		t.Fatalf("marshal save body: %v", err)
	}
	w := do(t, r, http.MethodPut, "/admin/theme-design/"+testDir+"/draft", string(body))
	if w.Code != http.StatusOK {
		t.Fatalf("save draft status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	m := dataOf(t, w)
	draft, _ := m["draft"].(map[string]any)
	return draft
}

// publishNormal drives POST publish (mode=update) and asserts 200.
func publishNormal(t *testing.T, r *gin.Engine) publishResult {
	t.Helper()
	w := do(t, r, http.MethodPost, "/admin/theme-design/"+testDir+"/publish", `{"mode":"update"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("publish status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	return decodePublish(t, w)
}

// TestD06 is the domain-06 builder entry for the theme-design HTTP layer
// (trace.tsv V41018/V41056/V41152/V41249/V41288/V41333). The service-level
// state machine is covered in service/builder/themedesign; these subtests assert
// the HTTP mapping only: the GVA code/data/msg envelope, the theme_design.read /
// .write / .publish permission gate (before any store access) and the error-code
// → status mapping (theme_design_dir_exists → 409, validation_failed → 422,
// not_found → 404). The G04 group carries the four cross-cutting acceptance
// assertions (publish conflict 409, sha256-idempotent re-publish, rollback
// draft-only, non-17-digit ts 422).
func TestD06(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("publish_mode_new_existing_dir_409", testPublishNewExistingDirConflict)
		t.Run("same_config_repeated_publish_no_new_version", testSameConfigRepeatedPublishNoNewVersion)
		t.Run("rollback_writes_draft_only_requires_republish", testRollbackDraftOnlyRequiresRepublish)
		t.Run("rollback_non_17_digit_ts_422", testRollbackNon17DigitTS)
	})
	t.Run("V41018", func(t *testing.T) {
		t.Run("draft_success_structure", testV41018Success)
		t.Run("draft_missing_dir_template_invalid_422", testV41018MissingDir)
		t.Run("draft_permission_read_required", testV41018Permission)
	})
	t.Run("V41056", func(t *testing.T) {
		t.Run("save_draft_success", testV41056Success)
		t.Run("save_draft_unknown_step_422", testV41056UnknownStep)
		t.Run("save_draft_bad_body_422", testV41056BadBody)
		t.Run("save_draft_permission_write_required", testV41056Permission)
	})
	t.Run("V41152", func(t *testing.T) {
		t.Run("publish_no_draft_422", testV41152NoDraft)
		t.Run("publish_bad_mode_422", testV41152BadMode)
		t.Run("publish_permission_publish_required", testV41152Permission)
	})
	t.Run("V41249", func(t *testing.T) {
		t.Run("history_success_newest_first", testV41249Success)
		t.Run("history_permission_read_required", testV41249Permission)
	})
	t.Run("V41288", func(t *testing.T) {
		t.Run("rollback_success_restores_draft", testV41288Success)
		t.Run("rollback_unknown_ts_not_found_404", testV41288UnknownTSNotFound)
		t.Run("rollback_permission_write_required", testV41288Permission)
	})
	t.Run("V41333", func(t *testing.T) {
		t.Run("activate_success_sets_active_and_invalidates", testV41333Success)
		t.Run("activate_not_wired_500", testV41333NotWired)
		t.Run("activate_permission_publish_required", testV41333Permission)
	})
}

// G04: publish mode=new on an existing dir → 409 theme_design_dir_exists.
func testPublishNewExistingDirConflict(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	const src = "mydir"
	const target = "existing"
	seedDir(t, store, src)
	seedDir(t, store, target)

	// Save a draft on the source so the publish reaches the mode=new clone step.
	saveDraft(t, r, "attributes", "hello")

	body := `{"mode":"new","new_dir":"existing","new_name":"New Theme"}`
	w := do(t, r, http.MethodPost, "/admin/theme-design/"+src+"/publish", body)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "theme_design_dir_exists" {
		t.Fatalf("error code = %q, want theme_design_dir_exists", code)
	}
}

// G04: republishing the same config produces no new version (sha256 idempotency
// surfaces through the HTTP layer as version == "").
func testSameConfigRepeatedPublishNoNewVersion(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	saveDraft(t, r, "attributes", "v1")

	p1 := publishNormal(t, r)
	if p1.Version == "" {
		t.Fatal("first publish version = empty, want a new version")
	}
	p2 := publishNormal(t, r)
	if p2.Version != "" {
		t.Fatalf("identical re-publish version = %q, want empty (idempotent)", p2.Version)
	}
	if p2.Dir != testDir {
		t.Fatalf("re-publish dir = %q, want %q", p2.Dir, testDir)
	}
}

// G04: rollback writes the snapshot back to draft only; published stays on the
// pre-rollback version until the next publish.
func testRollbackDraftOnlyRequiresRepublish(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	saveDraft(t, r, "attributes", "v1")
	p1 := publishNormal(t, r)
	ts1 := p1.HistoryTS

	saveDraft(t, r, "attributes", "v2")
	p2 := publishNormal(t, r)
	version2 := p2.Version

	body := `{"ts":"` + ts1 + `"}`
	w := do(t, r, http.MethodPost, "/admin/theme-design/"+testDir+"/rollback", body)
	if w.Code != http.StatusOK {
		t.Fatalf("rollback status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	m := dataOf(t, w)
	rolled, _ := m["draft"].(map[string]any)
	if got := footerOf(rolled); got != "v1" {
		t.Fatalf("rollback draft footer = %q, want v1", got)
	}

	// published stays v2, draft is v1.
	dv := decodeDraft(t, do(t, r, http.MethodGet, "/admin/theme-design/"+testDir+"/draft", ""))
	if got := footerOf(dv.Draft); got != "v1" {
		t.Fatalf("draft footer after rollback = %q, want v1", got)
	}
	if got := footerOf(dv.Published); got != "v2" {
		t.Fatalf("published footer after rollback = %q, want v2 (unchanged)", got)
	}

	// Re-publish: the rolled-back draft now takes effect.
	p3 := publishNormal(t, r)
	if p3.Version == "" || p3.Version == version2 {
		t.Fatalf("re-publish version = %q, want a new distinct version", p3.Version)
	}
	dv2 := decodeDraft(t, do(t, r, http.MethodGet, "/admin/theme-design/"+testDir+"/draft", ""))
	if got := footerOf(dv2.Published); got != "v1" {
		t.Fatalf("published footer after re-publish = %q, want v1", got)
	}
}

// G04: a non-17-digit rollback ts is validation_failed → 422.
func testRollbackNon17DigitTS(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	saveDraft(t, r, "attributes", "v1")
	publishNormal(t, r)

	for _, ts := range []string{"123", "2026121520390500", "202612152039050000", "not-a-timestamp"} {
		body := `{"ts":"` + ts + `"}`
		w := do(t, r, http.MethodPost, "/admin/theme-design/"+testDir+"/rollback", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("rollback(%q) status = %d, want 422 (body %s)", ts, w.Code, w.Body.String())
		}
		if code := decodeErr(t, w); code != "validation_failed" {
			t.Fatalf("rollback(%q) error code = %q, want validation_failed", ts, code)
		}
	}
}

// V41018: GET draft success shape (theme + draft + published + defaults + pb flag).
func testV41018Success(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	saveDraft(t, r, "attributes", "hello")

	w := do(t, r, http.MethodGet, "/admin/theme-design/"+testDir+"/draft", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	dv := decodeDraft(t, w)
	if dv.Theme != testDir {
		t.Fatalf("theme = %q, want %q", dv.Theme, testDir)
	}
	if got := footerOf(dv.Draft); got != "hello" {
		t.Fatalf("draft footer = %q, want hello", got)
	}
	if dv.Published != nil {
		t.Fatalf("published = %v, want null (nothing published yet)", dv.Published)
	}
	if dv.HasPublished {
		t.Fatalf("has_published = true, want false")
	}
	if dv.Defaults == nil {
		t.Fatal("defaults = nil, want factory defaults")
	}
	if !dv.PBTheme {
		t.Fatal("pb_theme = false, want true (allow-all default gate)")
	}
}

// V41018: GET draft on a missing dir → 422 template_invalid.
func testV41018MissingDir(t *testing.T) {
	svc, _ := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/theme-design/does-not-exist/draft", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "template_invalid" {
		t.Fatalf("error code = %q, want template_invalid", code)
	}
}

// V41018: a write-only actor is denied the read.
func testV41018Permission(t *testing.T) {
	svc, store := newService(t)
	seedDir(t, store, testDir)
	r := newRouter(NewThemeDesignApi(svc, staticActor{id: 1, set: writeSet()}))

	w := do(t, r, http.MethodGet, "/admin/theme-design/"+testDir+"/draft", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("write-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}

// V41056: PUT draft success writes and returns the draft.
func testV41056Success(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	draft := saveDraft(t, r, "attributes", "hello")
	if got := footerOf(draft); got != "hello" {
		t.Fatalf("draft footer = %q, want hello", got)
	}
}

// V41056: an unknown step is validation_failed → 422 (service whitelist).
func testV41056UnknownStep(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	w := do(t, r, http.MethodPut, "/admin/theme-design/"+testDir+"/draft", `{"step":"bogus","data":{}}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "validation_failed" {
		t.Fatalf("error code = %q, want validation_failed", code)
	}
}

// V41056: bad body shapes are validation_failed → 422.
func testV41056BadBody(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	for name, body := range map[string]string{
		"empty":           `{}`,
		"missing_step":    `{"data":{}}`,
		"null_step":       `{"step":null,"data":{}}`,
		"empty_step":      `{"step":"","data":{}}`,
		"non_string_step": `{"step":1,"data":{}}`,
		"missing_data":    `{"step":"attributes"}`,
		"null_data":       `{"step":"attributes","data":null}`,
		"array_data":      `{"step":"attributes","data":[]}`,
		"scalar_data":     `{"step":"attributes","data":1}`,
		"not_json":        `not-json`,
	} {
		t.Run(name, func(t *testing.T) {
			w := do(t, r, http.MethodPut, "/admin/theme-design/"+testDir+"/draft", body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
			}
			if code := decodeErr(t, w); code != "validation_failed" {
				t.Fatalf("error code = %q, want validation_failed", code)
			}
		})
	}
}

// V41056: a read-only actor is denied the write.
func testV41056Permission(t *testing.T) {
	svc, store := newService(t)
	seedDir(t, store, testDir)
	r := newRouter(NewThemeDesignApi(svc, staticActor{id: 1, set: readSet()}))

	w := do(t, r, http.MethodPut, "/admin/theme-design/"+testDir+"/draft", `{"step":"attributes","data":{}}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}

// V41152: publish with no draft → 422 theme_design_no_draft.
func testV41152NoDraft(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	w := do(t, r, http.MethodPost, "/admin/theme-design/"+testDir+"/publish", `{"mode":"update"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "theme_design_no_draft" {
		t.Fatalf("error code = %q, want theme_design_no_draft", code)
	}
}

// V41152: an invalid mode is validation_failed → 422 (v11 mode in {update,new}).
func testV41152BadMode(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	saveDraft(t, r, "attributes", "v1")

	for name, body := range map[string]string{
		"bogus_mode":  `{"mode":"bogus"}`,
		"number_mode": `{"mode":1}`,
		"not_json":    `not-json`,
	} {
		t.Run(name, func(t *testing.T) {
			w := do(t, r, http.MethodPost, "/admin/theme-design/"+testDir+"/publish", body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
			}
			if code := decodeErr(t, w); code != "validation_failed" {
				t.Fatalf("error code = %q, want validation_failed", code)
			}
		})
	}
}

// V41152: a read-only actor is denied the publish.
func testV41152Permission(t *testing.T) {
	svc, store := newService(t)
	seedDir(t, store, testDir)
	r := newRouter(NewThemeDesignApi(svc, staticActor{id: 1, set: readSet()}))

	w := do(t, r, http.MethodPost, "/admin/theme-design/"+testDir+"/publish", `{"mode":"update"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}

// V41249: GET history returns snapshots newest-first under the items envelope.
func testV41249Success(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	saveDraft(t, r, "attributes", "v1")
	p1 := publishNormal(t, r)
	saveDraft(t, r, "attributes", "v2")
	p2 := publishNormal(t, r)

	w := do(t, r, http.MethodGet, "/admin/theme-design/"+testDir+"/history", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	m := dataOf(t, w)
	items, ok := m["items"].([]any)
	if !ok {
		t.Fatalf("items = %T, want array (%v)", m["items"], m)
	}
	if len(items) != 2 {
		t.Fatalf("items len = %d, want 2 (%v)", len(items), items)
	}
	first := items[0].(map[string]any)["ts"].(string)
	second := items[1].(map[string]any)["ts"].(string)
	if first != p2.HistoryTS || second != p1.HistoryTS {
		t.Fatalf("history ts = [%q %q], want [%q %q] (newest first)", first, second, p2.HistoryTS, p1.HistoryTS)
	}
}

// V41249: a write-only actor is denied the history read.
func testV41249Permission(t *testing.T) {
	svc, store := newService(t)
	seedDir(t, store, testDir)
	r := newRouter(NewThemeDesignApi(svc, staticActor{id: 1, set: writeSet()}))

	w := do(t, r, http.MethodGet, "/admin/theme-design/"+testDir+"/history", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("write-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}

// V41288: rollback success restores the draft to the snapshot's content.
func testV41288Success(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	saveDraft(t, r, "attributes", "v1")
	p1 := publishNormal(t, r)
	saveDraft(t, r, "attributes", "v2")
	publishNormal(t, r)

	body := `{"ts":"` + p1.HistoryTS + `"}`
	w := do(t, r, http.MethodPost, "/admin/theme-design/"+testDir+"/rollback", body)
	if w.Code != http.StatusOK {
		t.Fatalf("rollback status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	m := dataOf(t, w)
	draft, _ := m["draft"].(map[string]any)
	if got := footerOf(draft); got != "v1" {
		t.Fatalf("rollback draft footer = %q, want v1", got)
	}
}

// V41288: rollback to an unknown (but 17-digit) ts → 404 not_found.
func testV41288UnknownTSNotFound(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	saveDraft(t, r, "attributes", "v1")
	publishNormal(t, r)

	w := do(t, r, http.MethodPost, "/admin/theme-design/"+testDir+"/rollback", `{"ts":"20261215203905000"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "not_found" {
		t.Fatalf("error code = %q, want not_found", code)
	}
}

// V41288: a read-only actor is denied the rollback write.
func testV41288Permission(t *testing.T) {
	svc, store := newService(t)
	seedDir(t, store, testDir)
	r := newRouter(NewThemeDesignApi(svc, staticActor{id: 1, set: readSet()}))

	w := do(t, r, http.MethodPost, "/admin/theme-design/"+testDir+"/rollback", `{"ts":"20261215203905000"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}

// V41333: activate success sets template.active and invalidates the page cache.
func testV41333Success(t *testing.T) {
	act := &recordingActivate{}
	inv := &recordingInvalidator{}
	svc, store := newService(t, themedesignsvc.WithActivateStore(act), themedesignsvc.WithCacheInvalidator(inv))
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	w := do(t, r, http.MethodPost, "/admin/theme-design/"+testDir+"/activate", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	m := dataOf(t, w)
	if m["dir"] != testDir || m["active"] != true {
		t.Fatalf("activate data = %v, want {dir:%s active:true}", m, testDir)
	}
	if len(act.dirs) != 1 || act.dirs[0] != testDir {
		t.Fatalf("SetActiveTemplate dirs = %v, want [%s]", act.dirs, testDir)
	}
	if inv.calls != 1 {
		t.Fatalf("InvalidateDefaultSite calls = %d, want 1", inv.calls)
	}
}

// V41333: activate without an ActivateStore surfaces the explicit not-wired
// error as 500 internal_error (never a fake success).
func testV41333NotWired(t *testing.T) {
	svc, store := newService(t)
	api := NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newRouter(api)

	seedDir(t, store, testDir)
	w := do(t, r, http.MethodPost, "/admin/theme-design/"+testDir+"/activate", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "internal_error" {
		t.Fatalf("error code = %q, want internal_error", code)
	}
	body := w.Body.String()
	if strings.Contains(body, "activate store not wired") {
		t.Fatalf("internal detail leaked into response: %s", body)
	}
}

// V41333: a read-only actor is denied the activate.
func testV41333Permission(t *testing.T) {
	svc, store := newService(t)
	seedDir(t, store, testDir)
	r := newRouter(NewThemeDesignApi(svc, staticActor{id: 1, set: readSet()}))

	w := do(t, r, http.MethodPost, "/admin/theme-design/"+testDir+"/activate", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}

// --- identity / default-deny counter-examples ------------------------------

// TestD06DenyNilActorAndResolveError covers the two remaining authorization
// boundaries shared by every endpoint: a nil actor (default deny) and an
// unresolvable identity (401). It uses the draft endpoint as the representative
// case, matching the sibling adapters' counter-example coverage.
func TestD06DenyNilActorAndResolveError(t *testing.T) {
	svc, store := newService(t)
	seedDir(t, store, testDir)

	// nil actor → default deny (403) and the service is never reached.
	r := newRouter(NewThemeDesignApi(svc, nil))
	w := do(t, r, http.MethodGet, "/admin/theme-design/"+testDir+"/draft", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("nil-actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}

	// identity resolve failure → 401.
	r2 := newRouter(NewThemeDesignApi(svc, staticActor{id: 1, err: errResolve}))
	w2 := do(t, r2, http.MethodGet, "/admin/theme-design/"+testDir+"/draft", "")
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("resolve-error status = %d, want 401 (body %s)", w2.Code, w2.Body.String())
	}
	if code := decodeErr(t, w2); code != "unauthorized" {
		t.Fatalf("error code = %q, want unauthorized", code)
	}
}

// failingListStore wraps an ObjectStore and injects a List failure, proving the
// adapter maps an object-storage read failure to 500 internal_error without
// leaking the underlying error text.
type failingListStore struct {
	inner storage.ObjectStore
	err   error
}

func (f failingListStore) Put(ctx context.Context, k string, c []byte) error {
	return f.inner.Put(ctx, k, c)
}
func (f failingListStore) Get(ctx context.Context, k string) ([]byte, error) {
	return f.inner.Get(ctx, k)
}
func (f failingListStore) Delete(ctx context.Context, k string) error { return f.inner.Delete(ctx, k) }
func (f failingListStore) Exists(ctx context.Context, k string) (bool, error) {
	return f.inner.Exists(ctx, k)
}
func (f failingListStore) List(context.Context, string) ([]string, error) { return nil, f.err }

// TestD06StoreReadFailureNoLeak is the fault-injection counter-example: an
// object-storage List failure (the first store access of Load's dir-existence
// check) must surface as 500 internal_error, never a silent success, and the
// underlying error text must never leak into the response.
func TestD06StoreReadFailureNoLeak(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	seedDir(t, store, testDir)
	secret := "synthetic store failure: dial tcp 10.0.0.1:3306"
	failing := failingListStore{inner: store, err: errors.New(secret)}
	ps := storage.New(failing)
	clock := &seqClock{t: fixedBase}
	svc := themedesignsvc.New(failing, themedesignsvc.PublisherFunc(ps.RebuildPageBuilderTheme), themedesignsvc.WithClock(clock.now))
	r := newRouter(NewThemeDesignApi(svc, staticActor{id: 1, set: wildcardSet()}))

	w := do(t, r, http.MethodGet, "/admin/theme-design/"+testDir+"/draft", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "internal_error" {
		t.Fatalf("error code = %q, want internal_error", code)
	}
	body := w.Body.String()
	for _, frag := range []string{"synthetic", "dial tcp", "10.0.0.1", "3306"} {
		if strings.Contains(body, frag) {
			t.Fatalf("internal detail leaked into response: %s", body)
		}
	}
}
